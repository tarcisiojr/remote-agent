package sharing

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// Este arquivo cuida de passar o trabalho adiante: o dono oferece o branch e um
// resumo, e quem recebe cria uma sandbox só dela. Nada do disco de um vai ao outro.

// handoffLife é por quanto tempo uma oferta espera.
const handoffLife = 7 * 24 * time.Hour

// Códigos de Refusal de uma oferta.
const (
	UnsentWork     = "unsent_work"
	BranchNotSent  = "branch_not_sent"
	BranchChanged  = "branch_changed"
	HandoffPending = "handoff_pending"
)

// handoffEnd é por que uma oferta deixou de valer, como a auditoria o diz.
type handoffEnd string

const (
	handoffExpired handoffEnd = "prazo"
	handoffLost    handoffEnd = "acesso ou política"
	handoffGone    handoffEnd = "sandbox apagada"
)

func (e handoffEnd) Error() string { return "a oferta acabou: " + string(e) }

// HandoffRequest é o pedido de passar o trabalho a alguém.
type HandoffRequest struct {
	Email string `json:"email"`
	// Branch e Commit são os que o dono viu: se mudaram, ele confere de novo.
	Branch  string `json:"branch"`
	Commit  string `json:"commit"`
	Summary string `json:"summary"`
	// LeaveUnsent diz que o dono sabe que o que não foi enviado fica para trás.
	LeaveUnsent bool `json:"leaveUnsent,omitempty"`
}

// Offer é a oferta como quem a fez a vê.
type Offer struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Branch    string    `json:"branch"`
	Commit    string    `json:"commit"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// HandoffOverview é o que o dono vê: se pode passar o trabalho, e a oferta que espera.
type HandoffOverview struct {
	Policy cp.SharingPolicy `json:"policy"`
	// Blocked é por que esta sandbox não pode ser passada adiante; vazio, pode.
	Blocked string `json:"blocked,omitempty"`
	Offer   *Offer `json:"offer,omitempty"`
}

// ReceivedHandoff é a oferta como quem a recebeu a vê. A sandbox de origem não
// aparece: aceitar não dá acesso a ela.
type ReceivedHandoff struct {
	ID        string    `json:"id"`
	OwnerName string    `json:"ownerName"`
	Title     string    `json:"title"`
	RepoURL   string    `json:"repoUrl"`
	Branch    string    `json:"branch"`
	Commit    string    `json:"commit"`
	Summary   string    `json:"summary"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	// Teams são os times em que a sandbox nova pode ficar, e vazio é nenhum. Sem a
	// lista, quem recebe escolhe como em qualquer criação.
	Teams []string `json:"teams,omitempty"`
}

// HandoffAcceptance é o que quem recebe escolhe. O repositório e o branch vêm da
// oferta.
type HandoffAcceptance struct {
	Blueprint    string `json:"blueprint,omitempty"`
	ConnectionID string `json:"connectionId,omitempty"`
	TeamID       string `json:"teamId,omitempty"`
	Size         string `json:"size,omitempty"`
}

// handoffBlock é por que a sandbox não pode ser passada adiante, e o tipo da recusa.
func handoffBlock(sb cp.Sandbox, policy cp.SharingPolicy) (string, error) {
	switch {
	case sb.RepoURL == "":
		return "Esta sandbox não tem repositório: não há branch para a pessoa continuar.", cp.ErrConflict
	case slices.Contains(sb.ShareTeams(), cp.ManyTeams):
		return "O conteúdo desta sandbox é de mais de um time, e por isso não pode ser passado adiante.", cp.ErrConflict
	case !policy.Handoff.Value && policy.Handoff.Origin == cp.FromTeam:
		return "O time não deixa passar o trabalho adiante.", cp.ErrForbidden
	case !policy.Handoff.Value:
		return "A organização não deixa passar o trabalho adiante.", cp.ErrForbidden
	}
	return "", nil
}

// Handoff é o que o dono pode passar adiante, e a oferta que espera resposta.
func (s *Service) Handoff(ctx context.Context, user cp.User, sandboxID string) (HandoffOverview, error) {
	look := s.look()
	sb, policy, err := s.owned(ctx, look, user, cp.HandOffSandbox, sandboxID)
	if err != nil {
		return HandoffOverview{}, err
	}
	out := HandoffOverview{Policy: policy}
	out.Blocked, _ = handoffBlock(sb, policy)
	list, err := s.store.Handoffs(ctx, cp.HandoffFilter{SandboxID: sb.ID})
	if err != nil || len(list) == 0 {
		return out, err
	}
	got, err := s.checkHandoff(ctx, look, list[0])
	if _, ended := errors.AsType[handoffEnd](err); ended {
		return out, nil
	}
	if err != nil {
		return HandoffOverview{}, err
	}
	out.Offer = got.offer()
	return out, nil
}

// OfferHandoff oferece o trabalho da sandbox do próprio user a outra pessoa.
func (s *Service) OfferHandoff(ctx context.Context, user cp.User, sandboxID string, req HandoffRequest) (*Offer, error) {
	look := s.look()
	sb, policy, err := s.owned(ctx, look, user, cp.HandOffSandbox, sandboxID)
	if err != nil {
		return nil, err
	}
	if why, kind := handoffBlock(sb, policy); kind != nil {
		return nil, fmt.Errorf("%w: %s", kind, why)
	}
	if sb.State != cp.StateRunning {
		return nil, fmt.Errorf("%w: ligue a sandbox para passar o trabalho adiante: só ela sabe o que já foi enviado", cp.ErrConflict)
	}
	// O dono como está no banco: os times dele podem ter mudado.
	owner, err := look.user(ctx, sb.OwnerID)
	if err != nil {
		return nil, err
	}
	person, err := s.guestByEmail(ctx, look, sb, owner, policy, strings.TrimSpace(req.Email), toReceive)
	if err != nil {
		return nil, err
	}
	summary, err := s.audit.CheckHandoffSummary(ctx, owner.ID, req.Summary)
	if err != nil {
		return nil, err
	}
	title := handoffTitle(sb)
	if err := s.audit.CheckHandoffTitle(ctx, owner.ID, title); err != nil {
		return nil, err
	}
	if err := s.audit.Accounts().CheckShared(ctx, sb.TeamID, sb.RepoURL); err != nil {
		return nil, err
	}
	commit, err := s.sentWork(ctx, user, sb, req)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC().Truncate(time.Microsecond) // como o banco guarda
	h := cp.Handoff{
		ID: ids.New("hof-"), SandboxID: sb.ID, OwnerID: owner.ID, UserID: person.ID, TeamID: person.team, Title: title,
		Branch: req.Branch, Commit: commit, Summary: summary, CreatedAt: now, ExpiresAt: now.Add(handoffLife),
	}
	// A que já não vale pode ainda não ter sido apagada, e ocuparia o lugar.
	if err := s.refreshHandoffs(ctx, look, cp.HandoffFilter{SandboxID: sb.ID}); err != nil {
		return nil, err
	}
	err = s.store.PutHandoff(ctx, h)
	if errors.Is(err, cp.ErrConflict) {
		return nil, &Refusal{HandoffPending, "este trabalho já foi oferecido e espera resposta; cancele a oferta para fazer outra"}
	}
	if err != nil {
		return nil, err
	}
	s.auditHandoff(ctx, user, "sandbox.handoff", h, person.User, "até="+h.ExpiresAt.Format(time.RFC3339))
	s.audit.NotifyHandoff(ctx, h, owner)
	return offered{h, sb, owner, person.User}.offer(), nil
}

// handoffTitle é o nome do trabalho para quem recebe, e o título da sandbox nova.
func handoffTitle(sb cp.Sandbox) string {
	name := []rune(cmp.Or(sb.Title, cp.RepoName(sb.RepoURL)))
	return string(name[max(0, len(name)-cp.MaxSandboxTitle):]) // o fim é o projeto
}

// sentWork pergunta de novo à sandbox o que está no servidor de código, e devolve o
// commit que a outra pessoa vai receber.
func (s *Service) sentWork(ctx context.Context, user cp.User, sb cp.Sandbox, req HandoffRequest) (string, error) {
	raw, err := s.audit.Changes(ctx, user, sb.ID, "")
	if err != nil {
		return "", err
	}
	var work protocol.Changes
	if err := json.Unmarshal(raw, &work); err != nil {
		return "", fmt.Errorf("%w: a sandbox não disse o que mudou", cp.ErrConflict)
	}
	switch {
	case !work.Repo:
		return "", fmt.Errorf("%w: não há um repositório na pasta de trabalho desta sandbox", cp.ErrConflict)
	case work.Sent == nil:
		return "", fmt.Errorf("%w: esta sandbox é de uma versão anterior e não diz se o branch foi enviado; envie-o, crie outra sandbox nesse branch e passe adiante por ela", cp.ErrConflict)
	case work.Branch == "" || work.Branch == "HEAD":
		return "", &Refusal{BranchNotSent, "o trabalho não está em um branch; crie um, envie-o e tente de novo"}
	case *work.Sent == "":
		return "", &Refusal{BranchNotSent, "o servidor de código ainda não tem este branch; envie-o e tente de novo"}
	case work.Origin == "" || cp.RepoKey(work.Origin) != cp.RepoKey(sb.RepoURL):
		return "", fmt.Errorf("%w: o origin do git não é o repositório desta sandbox, e a pessoa receberia outro código; aponte-o de volta, envie o branch e tente de novo", cp.ErrConflict)
	case work.Branch != req.Branch || *work.Sent != req.Commit:
		return "", &Refusal{BranchChanged, "o branch mudou desde que você abriu esta tela; confira e tente de novo"}
	}
	if err := cp.CheckHandoffBranch(work.Branch, *work.Sent); err != nil {
		return "", err
	}
	if left := work.Unsent; !req.LeaveUnsent {
		switch {
		case left == nil:
			return "", &Refusal{UnsentWork, "não foi possível conferir se falta enviar algo; confirme que quer passar assim mesmo"}
		case *left != (protocol.Unsent{}):
			return "", &Refusal{UnsentWork, "há trabalho que só existe nesta sandbox e não vai; envie-o ou confirme que quer passar assim mesmo"}
		}
	}
	return *work.Sent, nil
}

// CancelHandoff desfaz a oferta que espera resposta.
func (s *Service) CancelHandoff(ctx context.Context, user cp.User, sandboxID string) error {
	ctx, done := s.settle(ctx)
	defer done()
	sb, err := s.look().sandbox(ctx, sandboxID)
	if err == nil {
		err = cp.Authorize(user, cp.HandOffSandbox, sb.Resource())
	}
	if err != nil {
		return err
	}
	gone, err := s.store.DeleteHandoffs(ctx, cp.HandoffFilter{SandboxID: sb.ID})
	if err == nil && len(gone) == 0 {
		return cp.ErrNotFound
	}
	for _, h := range gone {
		s.auditHandoff(ctx, user, "sandbox.handoff_cancel", h, s.person(ctx, h.UserID), "")
	}
	return err
}

// ReceivedHandoffs são as ofertas que a pessoa pode responder agora.
func (s *Service) ReceivedHandoffs(ctx context.Context, user cp.User) ([]ReceivedHandoff, error) {
	out := []ReceivedHandoff{}
	if user.ID == "" {
		return out, nil
	}
	list, err := s.store.Handoffs(ctx, cp.HandoffFilter{UserID: user.ID})
	if err != nil {
		return nil, err
	}
	look := s.look()
	for _, h := range list {
		got, err := s.checkHandoff(ctx, look, h)
		if _, ended := errors.AsType[handoffEnd](err); ended || err == nil && !cp.Can(user, cp.AnswerHandoff, h.Resource()) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, got.received())
	}
	return out, nil
}

// AcceptHandoff cria para user uma sandbox no branch da oferta, com o que é de user:
// as contas, as variáveis, os limites e as regras.
func (s *Service) AcceptHandoff(ctx context.Context, user cp.User, id string, req HandoffAcceptance) (cp.Sandbox, error) {
	h, err := s.handoffFor(ctx, user, id)
	if err != nil {
		return cp.Sandbox{}, err
	}
	got, err := s.checkHandoff(ctx, s.look(), h)
	if _, ended := errors.AsType[handoffEnd](err); ended {
		return cp.Sandbox{}, cp.ErrHandoffGone
	}
	if err != nil {
		return cp.Sandbox{}, err
	}
	team := req.TeamID
	if allowed := got.teams(); allowed != nil {
		if team == "" {
			team = allowed[0]
		}
		if !slices.Contains(allowed, team) {
			return cp.Sandbox{}, fmt.Errorf("%w: a sandbox nova fica no time da sandbox de quem passou o trabalho", cp.ErrInvalidInput)
		}
	}
	sb, err := s.audit.CreateSandbox(ctx, user, cp.CreateSandboxRequest{
		Title: h.Title, Blueprint: cmp.Or(req.Blueprint, cp.AutoBlueprint), RepoURL: got.source.RepoURL, Branch: h.Branch,
		ConnectionID: req.ConnectionID, TeamID: team, Size: req.Size,
		Handoff: &cp.AcceptedHandoff{Handoff: h, OriginTeam: cp.JoinOrigins(got.source.OriginTeam, got.source.TeamID), AccountTeam: got.source.AccountTeam, FromName: got.owner.Name},
	})
	switch {
	case errors.Is(err, cp.ErrHandoffGone):
		return cp.Sandbox{}, err
	case errors.Is(err, cp.ErrNotFound): // para quem chama, "não encontrado" é a oferta
		return cp.Sandbox{}, fmt.Errorf("%w: o que você escolheu para a sandbox não existe mais", cp.ErrInvalidInput)
	case err != nil:
		return cp.Sandbox{}, err
	}
	ctx, done := s.settle(ctx)
	defer done()
	s.auditHandoff(ctx, user, "sandbox.handoff_accept", h, got.guest, "")
	s.audit.Audit(ctx, user, "sandbox.handoff_accept", sb.ID, fmt.Sprintf("de=%s branch=%s", got.owner.Email, h.Branch))
	s.audit.NotifyHandoffAnswer(ctx, h, got.guest, "aceitou o trabalho que você passou")
	return sb, nil
}

// RefuseHandoff recusa a oferta, que é apagada com o resumo.
func (s *Service) RefuseHandoff(ctx context.Context, user cp.User, id string) error {
	ctx, done := s.settle(ctx)
	defer done()
	h, err := s.handoffFor(ctx, user, id)
	if err != nil {
		return err
	}
	gone, err := s.store.DeleteHandoffs(ctx, cp.HandoffFilter{ID: h.ID, UserID: user.ID})
	if err == nil && len(gone) == 0 {
		return cp.ErrHandoffGone
	}
	if err != nil {
		return err
	}
	s.auditHandoff(ctx, user, "sandbox.handoff_refuse", h, user, "")
	s.audit.NotifyHandoffAnswer(ctx, h, user, "recusou o trabalho que você passou")
	return nil
}

// handoffFor acha a oferta, se ela é da pessoa. Para qualquer outra, ela não existe.
func (s *Service) handoffFor(ctx context.Context, user cp.User, id string) (cp.Handoff, error) {
	if id == "" || user.ID == "" {
		return cp.Handoff{}, cp.ErrHandoffGone
	}
	list, err := s.store.Handoffs(ctx, cp.HandoffFilter{ID: id, UserID: user.ID})
	if err != nil {
		return cp.Handoff{}, err
	}
	if len(list) != 1 {
		return cp.Handoff{}, cp.ErrHandoffGone
	}
	return list[0], cp.Authorize(user, cp.AnswerHandoff, list[0].Resource())
}

// offered é uma oferta que vale agora.
type offered struct {
	cp.Handoff
	source       cp.Sandbox
	owner, guest cp.User
}

func (o offered) offer() *Offer {
	return &Offer{ID: o.ID, Name: o.guest.Name, Email: o.guest.Email, Branch: o.Branch, Commit: o.Commit, CreatedAt: o.CreatedAt, ExpiresAt: o.ExpiresAt}
}

func (o offered) received() ReceivedHandoff {
	return ReceivedHandoff{
		ID: o.ID, OwnerName: cmp.Or(o.owner.Name, o.owner.Email), Title: o.Title, RepoURL: o.source.RepoURL, Branch: o.Branch, Commit: o.Commit,
		Summary: o.Summary, CreatedAt: o.CreatedAt, ExpiresAt: o.ExpiresAt, Teams: o.teams(),
	}
}

// teams são os times em que a sandbox nova pode ficar; nil, qualquer um de quem
// recebe. O que é de um time continua nele, e quem está fora dele, onde a
// organização deixa, recebe uma pessoal. O primeiro é o que vale sem escolha.
func (o offered) teams() []string {
	in := func(id string) bool {
		return slices.ContainsFunc(o.guest.Teams, func(m cp.Membership) bool { return m.TeamID == id })
	}
	switch {
	case o.source.TeamID != "" && in(o.source.TeamID):
		return []string{o.source.TeamID}
	case o.source.TeamID != "":
		return []string{""}
	case o.source.OriginTeam == "":
		return nil
	case in(o.source.OriginTeam):
		return []string{"", o.source.OriginTeam}
	}
	return []string{""}
}

// checkHandoff diz se a oferta ainda vale. Um erro do tipo handoffEnd é a recusa;
// outro, não deu para saber.
func (s *Service) checkHandoff(ctx context.Context, look *lookup, h cp.Handoff) (offered, error) {
	sb, err := look.sandbox(ctx, h.SandboxID)
	if err != nil {
		return offered{}, orEnd(err, handoffGone)
	}
	owner, err := look.user(ctx, h.OwnerID)
	if err != nil {
		return offered{}, orEnd(err, handoffLost)
	}
	person, err := look.user(ctx, h.UserID)
	if err != nil {
		return offered{}, orEnd(err, handoffLost)
	}
	policy, err := look.policy(ctx, sb)
	if err != nil {
		return offered{}, err
	}
	_, blocked := handoffBlock(sb, policy)
	_, teams := cp.ShareTeam(sb, owner, person, h.TeamID, policy.OutsideTeam.Value)
	switch {
	case !s.now().Before(h.ExpiresAt):
		return offered{}, handoffExpired
	case sb.State == cp.StateDeleting:
		return offered{}, handoffGone
	case blocked != nil || !teams || sb.OwnerID != h.OwnerID || cp.CheckOperator(owner) != nil || !canBeInvited(person, cp.AnswerHandoff, h.OwnerID, true):
		return offered{}, handoffLost
	}
	return offered{h, sb, owner, person}, nil
}

func orEnd(err error, why handoffEnd) error {
	if errors.Is(err, cp.ErrNotFound) {
		return why
	}
	return err
}

// refreshHandoffs apaga as ofertas do filtro que deixaram de valer.
func (s *Service) refreshHandoffs(ctx context.Context, look *lookup, f cp.HandoffFilter) error {
	list, err := s.store.Handoffs(ctx, f)
	if err != nil {
		return err
	}
	var failed error
	for _, h := range list {
		_, err := s.checkHandoff(ctx, look, h)
		why, ended := errors.AsType[handoffEnd](err)
		if !ended {
			failed = errors.Join(failed, err)
			continue
		}
		// Quem apagou é que avisa: outra resposta pode ter chegado antes.
		gone, err := s.store.DeleteHandoffs(ctx, cp.HandoffFilter{ID: h.ID})
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		s.handoffsEnded(ctx, gone, why)
	}
	return failed
}

// handoffsEnded registra o fim de ofertas que já não existem.
func (s *Service) handoffsEnded(ctx context.Context, gone []cp.Handoff, why handoffEnd) {
	for _, h := range gone {
		guest := s.person(ctx, h.UserID)
		s.auditHandoff(ctx, cp.Platform, "sandbox.handoff_end", h, guest, "motivo="+string(why))
		if why == handoffExpired {
			s.audit.NotifyHandoffAnswer(ctx, h, guest, "não respondeu, e a oferta venceu")
		}
	}
}

// person é a pessoa, para a auditoria; se não dá para ler, só o id.
func (s *Service) person(ctx context.Context, id string) cp.User {
	u, err := s.store.GetUser(ctx, id)
	if err != nil {
		return cp.User{ID: id, Email: id}
	}
	return u
}

// auditHandoff registra, na sandbox de origem, o que houve com a oferta. O resumo fica
// de fora.
func (s *Service) auditHandoff(ctx context.Context, actor cp.User, action string, h cp.Handoff, guest cp.User, more string) {
	s.audit.Audit(ctx, actor, action, h.SandboxID, strings.TrimSpace(fmt.Sprintf("para=%s branch=%s %s", guest.Email, h.Branch, more)))
}
