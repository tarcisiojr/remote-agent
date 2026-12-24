package sharing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

// Este arquivo cuida do que o dono abre num convite além da tela: as mudanças da sandbox,
// os anexos da sessão e o preview de uma porta (ver preview.go), uma permissão para cada. Nos
// dois primeiros quem recebe só lê, e cada leitura é uma conexão como a da tela: cai na hora
// em que o acesso acaba.

// PartOff é o fim da permissão com o convite ainda em vigor.
const PartOff Reason = "O dono não mostra mais isto."

// TooManyReads é a recusa de quem já lê coisas demais ao mesmo tempo.
var TooManyReads = Reason(fmt.Sprintf("Você já tem %d leituras de mudanças e anexos em andamento, somando todas as sessões. Espere uma delas terminar.", maxReads))

// Códigos de Refusal das permissões.
const (
	PartNotGiven   = "access_not_given"
	PartNotOffered = "access_not_offered"
	PortClosed     = "port_closed"
	SandboxAway    = "sandbox_away"
)

// partActions é a ação de ler cada parte, e partNames, o nome dela na auditoria.
var (
	partActions = map[cp.SharePart]cp.Action{cp.ShareChanges: cp.ReadSharedChanges, cp.ShareAttachments: cp.ReadSharedAttachments, cp.SharePreview: cp.OpenSharedPreview}
	partNames   = map[cp.SharePart]string{cp.ShareChanges: "mudanças", cp.ShareAttachments: "anexos", cp.SharePreview: "preview"}
	partOffers  = map[cp.SharePart]string{cp.ShareChanges: "mostrar as mudanças", cp.ShareAttachments: "mostrar os anexos", cp.SharePreview: "abrir o preview a quem acompanha"}
)

var (
	errPartNotGiven = &Refusal{PartNotGiven, "o dono não abriu isto neste convite"}
	errSandboxAway  = &Refusal{SandboxAway, "a sandbox não respondeu; tente de novo"}
	errOldSandbox   = &Refusal{SandboxOutdated, "esta sandbox é de antes deste recurso; os anexos só aparecem em uma sandbox nova"}
)

// opens diz se o convidado pode usar a parte agora.
func (a access) opens(p cp.SharePart) bool {
	return a.share.Opens(p, a.sandbox, a.policy) && cp.Can(a.guest, partActions[p], a.share.Resource())
}

// port é a porta que o convidado pode abrir agora; zero, nenhuma.
func (a access) port() int {
	if !a.opens(cp.SharePreview) {
		return 0
	}
	return a.share.PreviewPort
}

// AccessRequest é o que o dono mostra a alguém que já convidou, ou a todos os que
// convidou por um time. A permissão que não vem fica como está: quem pede pode não saber
// que ela mudou.
type AccessRequest struct {
	ShareID     string `json:"shareId,omitempty"`
	TeamID      string `json:"teamId,omitempty"`
	Changes     *bool  `json:"changes,omitempty"`
	Attachments *bool  `json:"attachments,omitempty"`
	// PreviewPort é a porta que a pessoa passa a abrir; zero fecha o preview.
	PreviewPort *int `json:"previewPort,omitempty"`
}

// wants é o que se pediu da parte, e a porta, no preview; nil, nada.
func (r AccessRequest) wants(p cp.SharePart) (on *bool, port int) {
	switch p {
	case cp.ShareChanges:
		return r.Changes, 0
	case cp.ShareAttachments:
		return r.Attachments, 0
	}
	if r.PreviewPort == nil {
		return nil, 0
	}
	return new(*r.PreviewPort != 0), *r.PreviewPort
}

// check confere o pedido em si.
func (r AccessRequest) check() error {
	switch {
	case (r.ShareID == "") == (r.TeamID == ""):
		return fmt.Errorf("%w: escolha um convite ou um time", cp.ErrInvalidInput)
	case r.Changes == nil && r.Attachments == nil && r.PreviewPort == nil:
		return fmt.Errorf("%w: diga o que ligar ou desligar", cp.ErrInvalidInput)
	case r.PreviewPort != nil && *r.PreviewPort != 0 && !protocol.ValidPort(*r.PreviewPort):
		return fmt.Errorf("%w: porta inválida", cp.ErrInvalidInput)
	}
	return nil
}

// SetAccess liga e desliga o que os convites mostram. Desligar derruba na hora quem
// estava lendo.
func (s *Service) SetAccess(ctx context.Context, user cp.User, sandboxID, session string, req AccessRequest) error {
	ctx, done := s.settle(ctx)
	defer done()
	look := s.look()
	sb, policy, err := s.owned(ctx, look, user, cp.ShareSession, sandboxID)
	if err != nil {
		return err
	}
	if err := req.check(); err != nil {
		return err
	}
	shares, err := s.store.SessionShares(ctx, cp.ShareFilter{ID: req.ShareID, SandboxID: sb.ID, Session: session})
	if err != nil {
		return err
	}
	if req.TeamID != "" { // quem foi convidado pelo nome tem as permissões dele
		shares = slices.DeleteFunc(shares, func(o cp.SessionShare) bool { return o.ByName || o.TeamID != req.TeamID })
	}
	valid, seen := shares[:0], access{}
	for _, o := range shares {
		got, err := s.check(ctx, look, o)
		if _, refused := errors.AsType[Reason](err); refused {
			continue
		}
		if err != nil {
			return err
		}
		valid, seen = append(valid, o), got
	}
	if len(valid) == 0 {
		return cp.ErrNotFound
	}
	set := func(on bool) error {
		for _, p := range cp.ShareParts {
			want, port := req.wants(p)
			if want == nil || *want != on {
				continue
			}
			for _, o := range valid {
				if err := s.setPart(ctx, user, sb, o, p, on, port, ""); err != nil {
					return err
				}
			}
		}
		return nil
	}
	// Desligar vem primeiro: uma recusa ao ligar não o impede.
	if err := set(false); err != nil {
		return err
	}
	for _, p := range cp.ShareParts {
		if want, _ := req.wants(p); want != nil && *want && !policy.Part(p).Value {
			return &Refusal{PartNotOffered, "a organização ou o time não deixa " + partOffers[p]}
		}
	}
	if req.Attachments != nil && *req.Attachments && seen.noAttachments {
		return errOldSandbox
	}
	if on, port := req.wants(cp.SharePreview); on != nil && *on && !slices.Contains(seen.ports, port) {
		return &Refusal{PortClosed, fmt.Sprintf("a porta %d não está aberta na sandbox; suba a aplicação e tente de novo", port)}
	}
	return set(true)
}

// setPart grava a permissão, e só então derruba quem a usava: quem abrir no meio confere de
// novo e não a acha. port é a do preview: trocá-la derruba quem estava na outra. why é o
// motivo na auditoria, quando não foi o dono.
func (s *Service) setPart(ctx context.Context, actor cp.User, sb cp.Sandbox, o cp.SessionShare, p cp.SharePart, on bool, port int, why string) error {
	var team *string
	action := "session.access_off"
	if on {
		team, action = &sb.TeamID, "session.access_on"
	}
	changed, err := s.store.SetSharePart(ctx, o.ID, p, team, port)
	// Sem o banco, a permissão fica e o dono vê a falha; quem a usava sai do mesmo jeito.
	if !on || err == nil && p == cp.SharePreview {
		s.watching.cutPart(o.ID, p, port, PartOff)
	}
	if err != nil {
		return err
	}
	if changed {
		detail := fmt.Sprintf("sessão=%s com=%s acesso=%s", o.Session, s.person(ctx, o.UserID).Email, partNames[p])
		if on && port != 0 {
			detail += fmt.Sprintf(" porta=%d", port)
		}
		if why != "" {
			detail += " motivo=" + why
		}
		s.audit.Audit(ctx, actor, action, o.SandboxID, detail)
	}
	return nil
}

// dropParts apaga as permissões que não valem mais: a política mudou, ou a sandbox foi
// para outro time. Desfazer a mudança não as devolve.
func (s *Service) dropParts(ctx context.Context, got access) error {
	var failed error
	for _, p := range cp.ShareParts {
		if !got.share.Gives(p) || got.opens(p) {
			continue
		}
		why := "a sandbox mudou de time"
		if !got.policy.Part(p).Value {
			why = "a regra foi desligada"
		}
		if err := s.setPart(ctx, cp.Platform, got.sandbox, got.share, p, false, 0, why); err != nil && !errors.Is(err, cp.ErrNotFound) {
			failed = err
		}
	}
	return failed
}

// read começa a leitura de uma parte. O contexto devolvido acaba com o acesso; quem chama
// fecha no fim.
func (s *Service) read(ctx context.Context, user cp.User, shareID string, p cp.SharePart, signedIn func(context.Context) error) (*Watch, access, error) {
	got, err := s.readable(ctx, user, shareID, p)
	if err != nil {
		return nil, access{}, err
	}
	w, err := s.connect(ctx, got, p, signedIn)
	if err != nil {
		return nil, access{}, err
	}
	// Quem desligou entre a conferência e o registro não achou esta leitura.
	if _, err := s.readable(ctx, user, shareID, p); err != nil {
		w.Close()
		return nil, access{}, err
	}
	return w, got, nil
}

func (s *Service) readable(ctx context.Context, user cp.User, shareID string, p cp.SharePart) (access, error) {
	got, err := s.usable(ctx, user, shareID)
	if err == nil && !got.opens(p) {
		err = errPartNotGiven
	}
	return got, err
}

// finish confere, com a resposta pronta, se ela ainda pode ser entregue. err é a falha de
// quem a montou.
func (s *Service) finish(ctx context.Context, w *Watch, user cp.User, p cp.SharePart, err error) error {
	if why, ended := errors.AsType[Reason](context.Cause(w)); ended {
		return why
	}
	switch {
	case errors.Is(err, cp.ErrNotFound):
		return cp.ErrNotFound
	case errors.Is(err, cp.ErrSandboxOutdated):
		return errOldSandbox
	case err != nil:
		// O motivo pode trazer o que a sandbox disse, que é da conta do dono.
		s.log.WarnContext(ctx, "a sandbox não respondeu a quem acompanha", "sandbox", w.SandboxID, "acesso", p, "erro", err)
		return errSandboxAway
	}
	_, err = s.readable(ctx, user, w.ID, p)
	return err
}

// Changes é o que mudou na sandbox, para quem foi convidado: com path vazio, os commits e
// os arquivos (protocol.Changes); com ele, o diff do arquivo (protocol.FileDiff). O diário
// dos agentes não vai: traz as instruções e os comandos de todas as sessões.
func (s *Service) Changes(ctx context.Context, user cp.User, shareID, path string, signedIn func(context.Context) error) (any, error) {
	w, got, err := s.read(ctx, user, shareID, cp.ShareChanges, signedIn)
	if err != nil {
		return nil, err
	}
	defer w.Close()
	if protocol.ReservedPath(path) { // não é um arquivo
		return nil, cp.ErrNotFound
	}
	var out any
	raw, err := s.queries.ask(w, queryKey{w.SandboxID, got.owner.ID, path}, func(ctx context.Context) (json.RawMessage, error) {
		return s.audit.Changes(ctx, got.owner, w.SandboxID, path)
	})
	if err == nil {
		out, err = guestChanges(raw, path)
	}
	if err := s.finish(ctx, w, user, cp.ShareChanges, err); err != nil {
		return nil, err
	}
	return out, nil
}

// guestChanges deixa só o que quem acompanha pode ver. A lista é do que fica: um campo
// novo do agentd não passa sem alguém decidir.
func guestChanges(raw json.RawMessage, path string) (any, error) {
	if path != "" {
		var diff protocol.FileDiff
		err := json.Unmarshal(raw, &diff)
		return diff, err
	}
	var all protocol.Changes
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	return protocol.Changes{
		Repo: all.Repo, Branch: all.Branch, Base: all.Base, Truncated: all.Truncated,
		Commits: append([]protocol.Commit{}, all.Commits...), Files: append([]protocol.FileChange{}, all.Files...), Activity: []protocol.Activity{},
	}, nil
}

// Attachments são os anexos enviados na sessão do convite.
func (s *Service) Attachments(ctx context.Context, user cp.User, shareID string, signedIn func(context.Context) error) ([]protocol.Attachment, error) {
	w, got, err := s.read(ctx, user, shareID, cp.ShareAttachments, signedIn)
	if err != nil {
		return nil, err
	}
	defer w.Close()
	list, err := s.files.Attachments(w, w.SandboxID, w.Session, got.share.SessionCreatedAt)
	if err := s.finish(ctx, w, user, cp.ShareAttachments, err); err != nil {
		return nil, err
	}
	return guestAttachments(list), nil
}

// Download é um anexo a caminho de quem o baixa. O contexto dele acaba com o acesso: o
// que falta não é entregue.
type Download struct {
	*Watch
	Name string
	Body io.ReadCloser
	Size int64
}

// Download abre um anexo da sessão do convite. Quem chama fecha o Body e a conexão.
func (s *Service) Download(ctx context.Context, user cp.User, shareID, id string, signedIn func(context.Context) error) (*Download, error) {
	w, got, err := s.read(ctx, user, shareID, cp.ShareAttachments, signedIn)
	if err != nil {
		return nil, err
	}
	var file cp.AttachmentFile
	if err = cp.ErrNotFound; protocol.ValidFilename(id) {
		file, err = s.files.OpenAttachment(w, w.SandboxID, w.Session, got.share.SessionCreatedAt, id)
	}
	if failed := s.finish(ctx, w, user, cp.ShareAttachments, err); failed != nil {
		if err == nil {
			_ = file.Body.Close()
		}
		w.Close()
		return nil, failed
	}
	// Antes do primeiro byte: um download cortado também mostrou alguma coisa. O nome vai
	// entre aspas, para não se passar por outro campo.
	s.audit.Audit(ctx, user, "session.attachment_download", w.SandboxID, fmt.Sprintf("sessão=%s dono=%s arquivo=%q", w.Session, got.owner.Email, id))
	body := newSteady(file.Body, s.stallAfter, func() { w.cancel(Stalled) })
	return &Download{Watch: w, Name: protocol.VisibleName(id), Body: body, Size: file.Size}, nil
}
