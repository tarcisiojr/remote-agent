package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/gitpush"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

// gitServices são as únicas chamadas do protocolo git aceitas. Outras rotas do
// servidor, como a API REST, aceitariam a mesma credencial.
var gitServices = regexp.MustCompile(`^(.+)/(info/refs|git-upload-pack|git-receive-pack)$`)

// gitDenials são as respostas de um servidor que nega o repositório.
var gitDenials = []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound}

// gitHeaders são os cabeçalhos do git que seguem ao servidor.
var gitHeaders = []string{"Accept", "Accept-Encoding", "Content-Type", "Content-Encoding", "Git-Protocol", "User-Agent"}

// gitCall é uma chamada do git de uma sandbox, já conferida.
type gitCall struct {
	target *url.URL
	repo   string // endereço do repositório pedido
	push   bool
	own    bool // é o repositório da sandbox, o único que recebe a credencial
}

// parseGitCall confere a chamada e monta o endereço no servidor da conta.
func parseGitCall(r *http.Request, access cp.GitAccess) (gitCall, error) {
	host, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, protocol.PlatformGitPath), "/")
	base, err := url.Parse(access.BaseURL)
	if err != nil || !scm.SameHost(base.Scheme+"://"+host, access.BaseURL) {
		return gitCall{}, errors.New("servidor diferente do repositório desta sandbox")
	}
	m := gitServices.FindStringSubmatch(rest)
	if m == nil {
		return gitCall{}, errors.New("só clone, fetch e push passam por aqui")
	}
	if !scm.CleanPath(m[1]) {
		return gitCall{}, errors.New("caminho de repositório inválido")
	}
	service, method, query := m[2], http.MethodPost, ""
	if service == "info/refs" {
		service, method = r.URL.Query().Get("service"), http.MethodGet
		query = "service=" + service
	}
	if r.Method != method || (service != "git-upload-pack" && service != "git-receive-pack") {
		return gitCall{}, errors.New("só clone, fetch e push passam por aqui")
	}
	repo := strings.TrimSuffix(m[1], ".git")
	mine, err := scm.ProjectPath(access.RepoURL, access.BaseURL)
	call := gitCall{
		repo: (&url.URL{Scheme: base.Scheme, Host: base.Host, Path: "/" + repo}).String(),
		// Sempre com ".git": sem ele, o GitLab redireciona, e o git da sandbox
		// seguiria direto ao servidor, sem a credencial.
		target: &url.URL{Scheme: base.Scheme, Host: base.Host, Path: "/" + repo + ".git/" + m[2], RawQuery: query},
		push:   service == "git-receive-pack",
		own:    err == nil && strings.EqualFold(repo, mine),
	}
	if call.push && access.ReadOnly {
		return gitCall{}, errors.New("esta sandbox só lê o repositório")
	}
	if call.push && !call.own {
		return gitCall{}, errors.New("esta sandbox só publica no repositório dela")
	}
	return call, nil
}

// gitAccess acha a credencial do pedido. O de um editor no navegador é o da sandbox dele,
// enquanto ele estiver aberto; o cancelamento do contexto devolvido o segue.
func (s *Server) gitAccess(r *http.Request) (cp.GitAccess, *http.Request, context.CancelFunc, error) {
	id := r.Header.Get(protocol.EditorHeader)
	if id == "" {
		access, err := s.svc.AgentGit(r.Context(), r.Header.Get(protocol.SandboxHeader))
		return access, r, func() {}, err
	}
	editor, err := s.webEditor.Git(r.Context(), id)
	if err != nil {
		return cp.GitAccess{}, r, func() {}, err
	}
	access, err := s.svc.AgentGit(r.Context(), editor.SandboxID)
	access.Editor = cp.EditorGit{ID: id, OpenedBy: editor.OpenedBy}
	ctx, cancel := context.WithCancelCause(r.Context())
	go func() {
		select {
		case <-editor.Over:
			cancel(errEditorOver)
		case <-ctx.Done():
		}
	}()
	return access, r.WithContext(ctx), func() { cancel(nil) }, err
}

// errEditorOver interrompe o git de um editor que acabou no meio do pedido.
var errEditorOver = errors.New("o editor foi encerrado antes de o git terminar")

// gitProxy leva o git das sandboxes, e o do editor no navegador delas, ao GitLab ou GitHub.
// A credencial é acrescentada aqui e só no repositório da sandbox; nos demais do mesmo
// servidor, a leitura é anônima e passa pelas listas da organização e do time.
func (s *Server) gitProxy() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		access, r, done, err := s.gitAccess(r)
		defer done()
		if off, is := errors.AsType[*cp.WebEditorOffError](err); is {
			gitRefuse(w, http.StatusForbidden, off.Error())
			return
		}
		if err != nil {
			gitRefuse(w, http.StatusForbidden, s.agentError(r.Context(), r.Header.Get(protocol.SandboxHeader), err).Error())
			return
		}
		call, err := parseGitCall(r, access)
		if err != nil {
			gitRefuse(w, http.StatusForbidden, err.Error())
			return
		}
		if !call.own && access.Editor.ID != "" {
			gitRefuse(w, http.StatusForbidden, "o editor no navegador só fala com o repositório desta sandbox")
			return
		}
		if !call.own {
			if err := s.svc.CheckGitRead(r.Context(), access, call.repo); err != nil {
				gitRefuse(w, http.StatusForbidden, s.agentError(r.Context(), access.SandboxID, err).Error())
				return
			}
		}
		if call.push && r.Method == http.MethodPost {
			if refusal := s.checkPush(r, access); refusal != nil {
				refusal(w)
				return
			}
		}
		part, isPart := cp.PartOf(access.Task)
		token := ""
		if call.own {
			if token, err = s.svc.GitToken(r.Context(), access, call.push); err != nil {
				gitRefuse(w, http.StatusForbidden, s.agentError(r.Context(), access.SandboxID, err).Error())
				return
			}
		}
		proxy := &httputil.ReverseProxy{
			Transport: s.cfg.GitTransport,
			Rewrite: func(p *httputil.ProxyRequest) {
				p.Out.URL, p.Out.Host = call.target, call.target.Host
				p.Out.Header = http.Header{}
				for _, name := range gitHeaders {
					if v := p.In.Header.Get(name); v != "" {
						p.Out.Header.Set(name, v)
					}
				}
				if isPart { // a lista de branches vem no protocolo original, que se sabe filtrar
					p.Out.Header.Del("Git-Protocol")
					p.Out.Header.Del("Accept-Encoding")
				}
				if call.own {
					p.Out.SetBasicAuth(access.Username, token)
				}
			},
			ModifyResponse: func(resp *http.Response) error {
				if call.own && access.Connection.Auth == cp.AuthInstallation && slices.Contains(gitDenials, resp.StatusCode) {
					if err := s.svc.GitRefused(r.Context(), access, call.push); err != nil {
						_ = resp.Body.Close()
						return &scm.StoppedError{Err: err}
					}
				}
				if isPart && call.own && r.Method == http.MethodGet && resp.StatusCode == http.StatusOK {
					if err := hideRefs(resp, part); err != nil {
						return err
					}
				}
				return explainUnauthorized(resp, call.own, access.Connection)
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
				if context.Cause(r.Context()) == errEditorOver {
					gitRefuse(w, http.StatusForbidden, errEditorOver.Error())
					return
				}
				var stopped *scm.StoppedError
				if errors.As(err, &stopped) { // o acesso acabou no meio do caminho
					gitRefuse(w, http.StatusForbidden, s.agentError(r.Context(), access.SandboxID, stopped.Err).Error())
					return
				}
				s.log.WarnContext(r.Context(), "git da sandbox falhou", "sandbox", access.SandboxID, "servidor", call.target.Host, "erro", err)
				gitRefuse(w, http.StatusBadGateway, "o servidor git não respondeu")
			},
		}
		proxy.ServeHTTP(w, r)
	})
}

// hideRefs tira da lista do servidor os branches das outras partes: uma não lê o trabalho da
// outra, que é de um agente com outras instruções.
func hideRefs(resp *http.Response, part cp.PartRef) error {
	defer func() { _ = resp.Body.Close() }()
	if resp.Header.Get("Content-Encoding") != "" {
		return gitpush.ErrRefs
	}
	body, err := gitpush.FilterRefs(resp.Body, part.Sees)
	if err != nil {
		return err
	}
	resp.Body, resp.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	return nil
}

// explainUnauthorized troca o 401 do servidor: para o git, ele significaria que
// o token da sandbox está errado.
func explainUnauthorized(resp *http.Response, own bool, c cp.Connection) error {
	resp.Header.Del("Set-Cookie")
	if resp.StatusCode != http.StatusUnauthorized {
		return nil
	}
	_ = resp.Body.Close()
	message := "repositório privado ou inexistente; esta sandbox só tem acesso ao repositório dela\n"
	switch {
	case own && c.Auth == cp.AuthInstallation:
		message = "o servidor recusou o acesso da conta do time; repita o comando e, se continuar, avise quem cuida do time\n"
	case own && c.TeamID != "":
		message = "a conta de código do time não tem acesso a este repositório, ou o token dela venceu; avise quem cuida do time\n"
	case own && c.Auth == cp.AuthOAuth:
		// Um pedido com corpo não se repete sozinho, e o acesso pode ter sido trocado agora.
		message = "o servidor recusou o acesso da conta conectada; repita o comando e, se continuar, confira a conta em Configurações → Contas de código\n"
	case own:
		message = "a conta conectada não tem acesso a este repositório; confira o token em Configurações\n"
	}
	resp.StatusCode, resp.Status = http.StatusForbidden, ""
	resp.Header = http.Header{"Content-Type": {"text/plain; charset=utf-8"}}
	resp.Body, resp.ContentLength = io.NopCloser(strings.NewReader(message)), int64(len(message))
	return nil
}

// checkPush registra o que o push pede e de onde ele veio, e o recusa se as regras
// não o deixam. Lê só o começo do pedido, antes dos objetos.
func (s *Server) checkPush(r *http.Request, access cp.GitAccess) (refusal func(http.ResponseWriter)) {
	ctx, body := r.Context(), r.Body
	push, rest, err := gitpush.Read(body)
	r.Body = struct {
		io.Reader
		io.Closer
	}{rest, body}
	if err == nil && len(push.Updates) == 0 {
		return nil // o git testa a credencial antes de um push grande
	}
	what := push.Describe(err)
	if refused := s.svc.RefusePush(ctx, access, push, err); refused.Why != "" {
		what += " recusado" + refused.Note
		refusal = func(w http.ResponseWriter) { refusePush(w, r, push, refused.Why) }
	}
	// O pedido fica registrado mesmo que quem o fez já tenha ido embora.
	s.svc.AuditPush(context.WithoutCancel(ctx), access, r.Header.Get(protocol.SessionHeader), what)
	return refusal
}

// refusePush responde como o servidor git, para o motivo aparecer a quem fez o push.
func refusePush(w http.ResponseWriter, r *http.Request, push gitpush.Push, why string) {
	answer, ok := push.Refuse(why)
	if !ok {
		gitRefuse(w, http.StatusForbidden, why)
		return
	}
	_, _ = io.Copy(io.Discard, r.Body) // o git só lê a resposta depois de enviar tudo
	w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
	_, _ = io.WriteString(w, answer)
}

// gitRefuse responde em texto puro, que o git mostra à pessoa.
func gitRefuse(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, message+"\n")
}
