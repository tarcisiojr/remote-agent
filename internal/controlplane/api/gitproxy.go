package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

// gitServices são as únicas chamadas do protocolo git aceitas. Outras rotas do
// servidor, como a API REST, aceitariam a mesma credencial.
var gitServices = regexp.MustCompile(`^(.+)/(info/refs|git-upload-pack|git-receive-pack)$`)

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
	if call.push && !call.own {
		return gitCall{}, errors.New("esta sandbox só publica no repositório dela")
	}
	return call, nil
}

// gitProxy leva o git das sandboxes ao GitLab ou GitHub. A credencial é
// acrescentada aqui e só no repositório da sandbox; nos demais do mesmo
// servidor, a leitura é anônima e passa pelas listas da organização e do time.
func (s *Server) gitProxy() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		access, err := s.svc.AgentGit(r.Context(), r.Header.Get(protocol.SandboxHeader))
		if err != nil {
			gitRefuse(w, http.StatusForbidden, s.agentError(r.Context(), r.Header.Get(protocol.SandboxHeader), err).Error())
			return
		}
		call, err := parseGitCall(r, access)
		if err != nil {
			gitRefuse(w, http.StatusForbidden, err.Error())
			return
		}
		if !call.own {
			if err := s.svc.CheckGitRead(r.Context(), access, call.repo); err != nil {
				gitRefuse(w, http.StatusForbidden, s.agentError(r.Context(), access.SandboxID, err).Error())
				return
			}
		}
		if call.push && r.Method == http.MethodPost {
			s.svc.Audit(r.Context(), access.Owner, "git.push", access.SandboxID, access.RepoURL)
		}
		proxy := &httputil.ReverseProxy{
			Rewrite: func(p *httputil.ProxyRequest) {
				p.Out.URL, p.Out.Host = call.target, call.target.Host
				p.Out.Header = http.Header{}
				for _, name := range gitHeaders {
					if v := p.In.Header.Get(name); v != "" {
						p.Out.Header.Set(name, v)
					}
				}
				if call.own {
					p.Out.SetBasicAuth(access.Username, access.Token)
				}
			},
			ModifyResponse: func(resp *http.Response) error { return explainUnauthorized(resp, call.own) },
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
				s.log.WarnContext(r.Context(), "git da sandbox falhou", "sandbox", access.SandboxID, "servidor", call.target.Host, "erro", err)
				gitRefuse(w, http.StatusBadGateway, "o servidor git não respondeu")
			},
		}
		proxy.ServeHTTP(w, r)
	})
}

// explainUnauthorized troca o 401 do servidor: para o git, ele significaria que
// o token da sandbox está errado.
func explainUnauthorized(resp *http.Response, own bool) error {
	resp.Header.Del("Set-Cookie")
	if resp.StatusCode != http.StatusUnauthorized {
		return nil
	}
	_ = resp.Body.Close()
	message := "repositório privado ou inexistente; esta sandbox só tem acesso ao repositório dela\n"
	if own {
		message = "a conta conectada não tem acesso a este repositório; confira o token em Configurações\n"
	}
	resp.StatusCode, resp.Status = http.StatusForbidden, ""
	resp.Header = http.Header{"Content-Type": {"text/plain; charset=utf-8"}}
	resp.Body, resp.ContentLength = io.NopCloser(strings.NewReader(message)), int64(len(message))
	return nil
}

// gitRefuse responde em texto puro, que o git mostra à pessoa.
func gitRefuse(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, message+"\n")
}
