// Package sharing cuida do que uma pessoa abre a outra: os convites para acompanhar
// uma sessão (quem convida, quem entra, quem está vendo, o que se sugere e o que
// encerra o acesso) e o trabalho passado adiante.
package sharing

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// maxShares é quantas pessoas uma sessão pode ter convidadas.
const maxShares = 100

// Store é o que o serviço guarda e consulta.
type Store interface {
	cp.ShareStore
	cp.SuggestionStore
	cp.HandoffStore
	cp.DriveStore
	ListWebLogins(ctx context.Context, userID string) ([]cp.WebLogin, error)
	GetSandbox(ctx context.Context, id string) (cp.Sandbox, error)
	GetUser(ctx context.Context, id string) (cp.User, error)
	ListUsers(ctx context.Context) ([]cp.User, error)
	Organization(ctx context.Context) (cp.Organization, error)
	GetTeam(ctx context.Context, id string) (cp.Team, error)
	ListMembers(ctx context.Context, teamID string) ([]cp.Member, error)
}

// Platform é o que o serviço das sandboxes faz por este.
type Platform interface {
	cp.Auditor
	// NotifyShare avisa quem recebeu um convite.
	NotifyShare(ctx context.Context, guestID string, owner cp.User, sb cp.Sandbox, shareID string)
	// NotifySuggestion avisa o dono de que há uma sugestão, sem o texto dela.
	NotifySuggestion(ctx context.Context, guest cp.User, sb cp.Sandbox, session string)
	// NotifyHandoff avisa a quem o trabalho foi oferecido, e NotifyHandoffAnswer, quem
	// ofereceu. Nenhum leva o resumo.
	NotifyHandoff(ctx context.Context, h cp.Handoff, owner cp.User)
	NotifyHandoffAnswer(ctx context.Context, h cp.Handoff, guest cp.User, answer string)
	// Changes é o que mudou na sandbox ligada, como ela conta agora.
	Changes(ctx context.Context, user cp.User, sandboxID, path string) (json.RawMessage, error)
	Accounts() cp.GitAccounts
	CheckHandoffSummary(ctx context.Context, ownerID, text string) (string, error)
	CheckHandoffTitle(ctx context.Context, ownerID, title string) error
	CreateSandbox(ctx context.Context, user cp.User, req cp.CreateSandboxRequest) (cp.Sandbox, error)
}

// Service cria e encerra os convites, e sabe quem está vendo cada sessão.
type Service struct {
	store  Store
	audit  Platform
	live   cp.LiveSource
	typist cp.Typist
	files  cp.AttachmentSource
	log    *slog.Logger
	now    func() time.Time
	// patience é quanto se espera o banco no que precisa terminar mesmo que quem
	// pediu tenha ido embora.
	patience time.Duration
	// stallAfter é quanto se espera por um pedaço de um anexo.
	stallAfter time.Duration
	// previews diz se a instalação tem um domínio de preview, e visitLinger, por quanto tempo
	// uma visita dura sem nenhum pedido; ver preview.go.
	previews    bool
	visitLinger time.Duration
	visits      visits
	// queries são as consultas de mudanças em andamento; ver reads.go.
	queries queries
	// watching são as conexões abertas; ver watch.go.
	watching watchers
	// driving são as de quem conduz; ver drive.go.
	driving driving
	// screens são as telas do dono; ver presence.go.
	screens screens
	// recording diz se uma sessão está sendo gravada; ver recording.go.
	recording func(sandboxID, session string) bool
	// notices são os avisos de sugestão ao dono; ver suggest.go.
	notices notices
}

// New cria o serviço. live diz quais sessões existem, typist digita nelas, e files lê os
// anexos delas.
func New(store Store, audit Platform, live cp.LiveSource, typist cp.Typist, files cp.AttachmentSource, log *slog.Logger) *Service {
	return &Service{store: store, audit: audit, live: live, typist: typist, files: files, log: log, now: time.Now, patience: 10 * time.Second, stallAfter: stallAfter, visitLinger: visitLinger}
}

// UsePreview diz que a instalação tem um domínio de preview. Chame antes da primeira
// conferência: sem ele, as permissões de preview são apagadas.
func (s *Service) UsePreview() { s.previews = true }

// settle é o contexto do que não para no meio: não acaba com o de quem pediu,
// mas também não espera para sempre um banco que travou.
func (s *Service) settle(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), s.patience)
}

// Request é um convite: a uma pessoa, pelo e-mail, ou a um time.
type Request struct {
	Email  string `json:"email,omitempty"`
	TeamID string `json:"teamId,omitempty"`
	// Seconds é o prazo. Sem ele, e só com o e-mail, fica o do convite que a pessoa já
	// tem.
	Seconds int64 `json:"seconds,omitempty"`
	// Level é o que a pessoa pode fazer; vazio é só ver.
	Level cp.ShareLevel `json:"level,omitempty"`
}

// Share é o convite como o dono o vê.
type Share struct {
	ID     string `json:"id"`
	UserID string `json:"userId"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	TeamID string `json:"teamId,omitempty"`
	// ByName diz que o dono convidou a pessoa, e não o time dela.
	ByName bool `json:"byName"`
	// Level é o que ela pode fazer.
	Level     cp.ShareLevel `json:"level"`
	ExpiresAt time.Time     `json:"expiresAt"`
	// Changes e Attachments dizem se ela vê as mudanças da sandbox e os anexos da sessão.
	Changes     bool `json:"changes"`
	Attachments bool `json:"attachments"`
	// PreviewPort é a porta da sandbox que ela abre no navegador; ausente, nenhuma.
	PreviewPort int `json:"previewPort,omitempty"`
	// Watching diz se a pessoa está vendo a sessão agora.
	Watching bool `json:"watching"`
	// Control vem quando a pessoa está no controle da sessão.
	Control *Control `json:"control,omitempty"`
}

// Received é o convite como quem recebeu o vê.
type Received struct {
	ID           string    `json:"id"`
	SandboxTitle string    `json:"sandboxTitle"`
	Session      string    `json:"session"`
	OwnerName    string    `json:"ownerName"`
	ExpiresAt    time.Time `json:"expiresAt"`
	// CanSuggest diz se quem recebeu pode escrever sugestões.
	CanSuggest bool `json:"canSuggest"`
	// CanSeeChanges e CanSeeAttachments dizem o que mais o dono abriu a ela.
	CanSeeChanges     bool `json:"canSeeChanges"`
	CanSeeAttachments bool `json:"canSeeAttachments"`
	// PreviewPort é a porta que ela pode abrir no navegador; ausente, nenhuma. PreviewUp diz
	// se algum programa da sandbox atende nela agora.
	PreviewPort int  `json:"previewPort,omitempty"`
	PreviewUp   bool `json:"previewUp"`
	// ControlUntil é até quando quem recebeu pode conduzir a sessão, se o dono deixou.
	ControlUntil *time.Time `json:"controlUntil,omitempty"`
	// Recording diz que o dono está gravando a sessão.
	Recording bool `json:"recording"`
}

// invitation é para que se convida alguém pelo e-mail, e como recusar.
type invitation struct {
	action cp.Action
	// unknown é a mesma resposta para o e-mail que ninguém usa e para o de quem a
	// política não deixa convidar: ela não conta quem tem conta na plataforma.
	unknown error
	own     error
	// auditor completa a frase que começa com o nome da pessoa.
	auditor string
}

var (
	toWatch = invitation{
		cp.WatchSession,
		fmt.Errorf("%w: não é possível compartilhar com este e-mail; confira se a pessoa já entrou na plataforma e divide um time com você", cp.ErrInvalidInput),
		fmt.Errorf("%w: esta sessão já é sua", cp.ErrInvalidInput),
		"só audita a plataforma, e não pode acompanhar a sessão de outra pessoa",
	}
	toReceive = invitation{
		cp.AnswerHandoff,
		fmt.Errorf("%w: não é possível passar o trabalho a este e-mail; confira se a pessoa já entrou na plataforma e divide com você o time desta sandbox", cp.ErrInvalidInput),
		fmt.Errorf("%w: este trabalho já é seu", cp.ErrInvalidInput),
		"só audita a plataforma, e não pode receber um trabalho",
	}
)

// Share convida alguém para uma sessão da sandbox do próprio user. Devolve os
// convites feitos.
func (s *Service) Share(ctx context.Context, user cp.User, sandboxID, session string, req Request) ([]Share, error) {
	look := s.look()
	sb, policy, born, err := s.shareable(ctx, look, user, sandboxID, session)
	if err != nil {
		return nil, err
	}
	switch {
	case (req.Email == "") == (req.TeamID == ""):
		return nil, fmt.Errorf("%w: escolha uma pessoa ou um time", cp.ErrInvalidInput)
	case !slices.Contains([]cp.ShareLevel{"", cp.ShareWatch, cp.ShareSuggest}, req.Level):
		return nil, fmt.Errorf("%w: a pessoa pode só ver (watch) ou também sugerir (suggest)", cp.ErrInvalidInput)
	case req.Level == cp.ShareSuggest && !policy.Suggest.Value:
		return nil, &Refusal{SuggestNotAllowed, "a organização ou o time não deixa sugerir em sessões compartilhadas"}
	case req.Seconds == 0 && req.Email != "": // o prazo de um convite que existe
	case req.Seconds < cp.MinShareSeconds || req.Seconds > policy.MaxSeconds.Value:
		return nil, fmt.Errorf("%w: o prazo vai de 5 minutos a %s", cp.ErrInvalidInput, time.Duration(policy.MaxSeconds.Value)*time.Second)
	}
	// O dono como está no banco: os times dele podem ter mudado.
	owner, err := look.user(ctx, sb.OwnerID)
	if err != nil {
		return nil, err
	}
	var guests []guest
	if req.TeamID != "" {
		guests, err = s.teamGuests(ctx, look, sb, owner, req.TeamID)
	} else {
		guests = make([]guest, 1)
		guests[0], err = s.guestByEmail(ctx, look, sb, owner, policy, strings.TrimSpace(req.Email), toWatch)
	}
	if err != nil {
		return nil, err
	}
	now := s.now().UTC().Truncate(time.Microsecond) // como o banco guarda
	until := now.Add(time.Duration(req.Seconds) * time.Second)
	if req.Seconds == 0 {
		if until, err = s.deadline(ctx, sb.ID, session, guests[0].ID, born, policy); err != nil {
			return nil, err
		}
	}
	shares := make([]cp.SessionShare, len(guests))
	for i, g := range guests {
		shares[i] = cp.SessionShare{
			ID: ids.New(cp.ShareIDPrefix), SandboxID: sb.ID, Session: session, OwnerID: sb.OwnerID, UserID: g.ID, TeamID: g.team,
			Level: cmp.Or(req.Level, cp.ShareWatch), CreatedAt: now, ExpiresAt: until, SessionCreatedAt: born, ByName: req.TeamID == "",
		}
	}
	asked := slices.Clone(shares)
	shares, err = s.store.PutSessionShares(ctx, shares, maxShares)
	if errors.Is(err, cp.ErrConflict) {
		return nil, fmt.Errorf("%w: uma sessão pode ser compartilhada com até %d pessoas", cp.ErrConflict, maxShares)
	}
	if err != nil {
		return nil, err
	}
	open, err := s.store.Suggestions(ctx, cp.SuggestionFilter{SandboxID: sb.ID, Session: session})
	if err != nil { // Refresh as retira em seguida
		s.log.WarnContext(ctx, "as sugestões de um convite que mudou não foram conferidas", "sandbox", sb.ID, "erro", err)
	}
	out := make([]Share, len(shares))
	for i, o := range shares {
		out[i] = s.view(access{share: o, sandbox: sb, policy: policy, guest: guests[i].User, until: o.ExpiresAt})
		s.audit.Audit(ctx, user, "session.share", sb.ID, fmt.Sprintf("sessão=%s com=%s até=%s nível=%s", session, guests[i].Email, until.Format(time.RFC3339), o.Level))
		if err := s.dropSuggestions(ctx, access{share: o, guest: guests[i].User, suggests: o.Level == cp.ShareSuggest}, open); err != nil {
			s.log.WarnContext(ctx, "as sugestões de quem não sugere mais não foram retiradas", "sandbox", sb.ID, "erro", err)
		}
		s.watching.extend(o.ID, until, s.now())
		if o.ID == asked[i].ID { // convite novo: só mudar o prazo não avisa de novo
			s.audit.NotifyShare(ctx, o.UserID, owner, sb, o.ID)
		}
	}
	return out, nil
}

// deadline é até quando vale o convite que a pessoa já tem na sessão nascida em born.
func (s *Service) deadline(ctx context.Context, sandboxID, session, userID string, born time.Time, policy cp.SharingPolicy) (time.Time, error) {
	shares, err := s.store.SessionShares(ctx, cp.ShareFilter{SandboxID: sandboxID, Session: session, UserID: userID})
	if err != nil {
		return time.Time{}, err
	}
	for _, o := range shares {
		if until := o.Until(policy); o.SessionCreatedAt.Equal(born) && s.now().Before(until) {
			return until, nil
		}
	}
	return time.Time{}, fmt.Errorf("%w: a pessoa não tem um convite em vigor; diga por quanto tempo vale um novo", cp.ErrInvalidInput)
}

// shareable confere se user pode convidar alguém para a sessão agora, e diz
// quando ela nasceu.
func (s *Service) shareable(ctx context.Context, look *lookup, user cp.User, sandboxID, session string) (cp.Sandbox, cp.SharingPolicy, time.Time, error) {
	sb, policy, err := s.owned(ctx, look, user, cp.ShareSession, sandboxID)
	if err != nil {
		return cp.Sandbox{}, cp.SharingPolicy{}, time.Time{}, err
	}
	if !policy.Watch.Value {
		return cp.Sandbox{}, cp.SharingPolicy{}, time.Time{}, fmt.Errorf("%w: a organização ou o time não deixa compartilhar sessões", cp.ErrForbidden)
	}
	live, err := look.live(ctx, sb.ID)
	if err != nil {
		return cp.Sandbox{}, cp.SharingPolicy{}, time.Time{}, err
	}
	born, exists := bornAt(live, session)
	if sb.State != cp.StateRunning || !exists {
		err = fmt.Errorf("%w: a sessão %q não está aberta", cp.ErrConflict, session)
	}
	return sb, policy, born, err
}

// owned é a sandbox em que user pode fazer a ação, e a política dela.
func (s *Service) owned(ctx context.Context, look *lookup, user cp.User, action cp.Action, sandboxID string) (cp.Sandbox, cp.SharingPolicy, error) {
	sb, err := look.sandbox(ctx, sandboxID)
	if err == nil {
		err = cp.Authorize(user, action, sb.Resource())
	}
	if err != nil {
		return cp.Sandbox{}, cp.SharingPolicy{}, err
	}
	policy, err := look.policy(ctx, sb)
	return sb, policy, err
}

// bornAt diz quando nasceu a sessão aberta com este nome, se houver uma.
func bornAt(live cp.LiveSandbox, name string) (time.Time, bool) {
	i := slices.IndexFunc(live.Sessions, func(o protocol.SessionInfo) bool { return o.Name == name })
	if i < 0 {
		return time.Time{}, false
	}
	return live.Sessions[i].CreatedAt, true
}

// guest é quem vai receber o convite, e o time que o liga ao dono.
type guest struct {
	cp.User
	team string
}

// canBeInvited diz se a pessoa pode ter um convite do dono para a ação, pelo nome ou
// pelo time, seja qual for a sandbox.
func canBeInvited(u cp.User, action cp.Action, ownerID string, byName bool) bool {
	return u.ID != ownerID && cp.CheckOperator(u) == nil && cp.Can(u, action, cp.Resource{OwnerID: ownerID, GuestID: u.ID, GuestByName: byName})
}

func (s *Service) guestByEmail(ctx context.Context, look *lookup, sb cp.Sandbox, owner cp.User, policy cp.SharingPolicy, email string, to invitation) (guest, error) {
	people, err := s.store.ListUsers(ctx)
	if err != nil {
		return guest{}, err
	}
	people = slices.DeleteFunc(people, func(u cp.User) bool { return u.Disabled || !strings.EqualFold(u.Email, email) })
	if email == "" || len(people) != 1 { // dois logins com o mesmo e-mail são duas contas: não adivinha
		return guest{}, to.unknown
	}
	person, err := look.user(ctx, people[0].ID)
	if err != nil {
		return guest{}, err
	}
	if person.ID == owner.ID {
		return guest{}, to.own
	}
	team, ok := cp.ShareTeam(sb, owner, person, "", policy.OutsideTeam.Value)
	if !ok {
		return guest{}, to.unknown
	}
	if !canBeInvited(person, to.action, owner.ID, true) {
		// Quem divide um time com o dono já aparece para ele: a recusa pode dizer
		// por quê.
		if team != "" {
			return guest{}, fmt.Errorf("%w: %s %s", cp.ErrInvalidInput, person.Name, to.auditor)
		}
		return guest{}, to.unknown
	}
	return guest{person, team}, nil
}

// teamGuests são as pessoas do time que podem receber o convite.
func (s *Service) teamGuests(ctx context.Context, look *lookup, sb cp.Sandbox, owner cp.User, teamID string) ([]guest, error) {
	if err := cp.CheckShare(owner, teamID); err != nil {
		return nil, err
	}
	members, err := s.store.ListMembers(ctx, teamID)
	if err != nil {
		return nil, err
	}
	out := []guest{}
	for _, m := range members {
		person, err := look.user(ctx, m.UserID)
		if err != nil {
			return nil, err
		}
		if team, ok := cp.ShareTeam(sb, owner, person, teamID, false); ok && canBeInvited(person, cp.WatchSession, owner.ID, false) {
			out = append(out, guest{person, team})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: ninguém deste time pode acompanhar esta sessão; quem administra a plataforma só entra se for convidado pelo nome", cp.ErrInvalidInput)
	}
	return out, nil
}

func (s *Service) view(a access) Share {
	return Share{
		ID: a.share.ID, UserID: a.guest.ID, Name: a.guest.Name, Email: a.guest.Email, TeamID: a.share.TeamID, ByName: a.share.ByName, Level: a.share.Level,
		ExpiresAt: a.until, Changes: a.opens(cp.ShareChanges), Attachments: a.opens(cp.ShareAttachments), PreviewPort: a.port(), Watching: s.watching.has(a.share.ID),
	}
}

// Overview é o que o dono vê de uma sessão: o que pode oferecer e a quem já
// ofereceu.
type Overview struct {
	Policy cp.SharingPolicy `json:"policy"`
	Shares []Share          `json:"shares"`
	// Suggestions são as que esperam resposta, da mais antiga para a mais nova.
	Suggestions []Suggestion `json:"suggestions"`
	// AttachmentsOutdated diz que a sandbox é de antes dos anexos por sessão, e não os
	// mostra a ninguém.
	AttachmentsOutdated bool `json:"attachmentsOutdated"`
	// Ports são as portas abertas na sandbox agora, entre as quais o dono escolhe a do preview.
	Ports []int `json:"ports"`
}

// Overview são a política e os convites em vigor de uma sessão, para o dono.
func (s *Service) Overview(ctx context.Context, user cp.User, sandboxID, session string) (Overview, error) {
	look := s.look()
	_, policy, err := s.owned(ctx, look, user, cp.ShareSession, sandboxID)
	if err != nil {
		return Overview{}, err
	}
	shares, err := s.store.SessionShares(ctx, cp.ShareFilter{SandboxID: sandboxID, Session: session})
	if err != nil {
		return Overview{}, err
	}
	controls, err := s.inForce(ctx, cp.DriveFilter{SandboxID: sandboxID})
	if err != nil {
		return Overview{}, err
	}
	out, valid := []Share{}, []access{}
	for _, o := range shares {
		access, err := s.check(ctx, look, o)
		if _, refused := errors.AsType[Reason](err); refused {
			continue
		}
		if err != nil {
			return Overview{}, err
		}
		share := s.view(access)
		if d, ok := controls[o.ID]; ok {
			if share.Control, err = s.ownerControl(ctx, access, d); err != nil {
				return Overview{}, err
			}
		}
		out, valid = append(out, share), append(valid, access)
	}
	live, err := look.live(ctx, sandboxID)
	if err != nil { // sem as portas, o resto continua servindo
		s.log.WarnContext(ctx, "as portas da sandbox não foram lidas", "sandbox", sandboxID, "erro", err)
	}
	suggestions, err := s.pending(ctx, sandboxID, session, allowedNames(valid))
	return Overview{
		Policy: policy, Shares: out, Suggestions: suggestions,
		AttachmentsOutdated: slices.ContainsFunc(valid, func(a access) bool { return a.noAttachments }), Ports: append([]int{}, live.Ports...),
	}, err
}

// Received são os convites que a pessoa pode usar agora.
func (s *Service) Received(ctx context.Context, user cp.User) ([]Received, error) {
	shares, err := s.store.SessionShares(ctx, cp.ShareFilter{UserID: user.ID})
	if err != nil || user.ID == "" {
		return nil, err
	}
	var controls map[string]cp.SessionDrive
	if len(shares) > 0 {
		if controls, err = s.inForce(ctx, cp.DriveFilter{}); err != nil {
			return nil, err
		}
	}
	look, out := s.look(), []Received{}
	for _, o := range shares {
		access, err := s.check(ctx, look, o)
		if _, refused := errors.AsType[Reason](err); refused || err == nil && !cp.Can(user, cp.WatchSession, o.Resource()) {
			continue
		}
		if err != nil {
			return nil, err
		}
		received := access.received()
		received.Recording = s.recorded(o.SandboxID, o.Session)
		if d, ok := controls[o.ID]; ok && access.drives {
			received.ControlUntil = &d.ExpiresAt
		}
		out = append(out, received)
	}
	return out, nil
}

// Stop encerra os convites da sandbox que o filtro escolhe, a pedido do dono, e
// derruba quem estava vendo. ErrNotFound se um convite pedido pelo id não existe.
func (s *Service) Stop(ctx context.Context, user cp.User, sandboxID string, f cp.ShareFilter) error {
	ctx, done := s.settle(ctx)
	defer done()
	sb, err := s.look().sandbox(ctx, sandboxID)
	if err == nil {
		err = cp.Authorize(user, cp.ShareSession, sb.Resource())
	}
	if err != nil {
		return err
	}
	f.SandboxID = sb.ID
	gone, err := s.end(ctx, user, "session.unshare", f, Revoked)
	if err == nil && f.ID != "" && gone == 0 {
		return cp.ErrNotFound
	}
	return err
}

// EndSession encerra os convites de uma sessão que acabou, ou de outra com o
// mesmo nome que vai abrir; session vazia é a sandbox toda. Se ela está sendo apagada, a
// oferta do trabalho acaba aqui: o banco a apaga junto, sem deixar registro.
func (s *Service) EndSession(ctx context.Context, sandboxID, session string) error {
	if sandboxID == "" {
		return nil
	}
	ctx, done := s.settle(ctx)
	defer done()
	_, err := s.end(ctx, cp.Platform, "session.share_end", cp.ShareFilter{SandboxID: sandboxID, Session: session}, SessionEnded)
	if session == "" {
		err = errors.Join(err, s.refreshHandoffs(ctx, s.look(), cp.HandoffFilter{SandboxID: sandboxID}))
	}
	return err
}

// end apaga os convites e só então derruba as conexões: quem abrir no meio
// confere de novo e não acha o convite.
func (s *Service) end(ctx context.Context, actor cp.User, action string, f cp.ShareFilter, why Reason) (int, error) {
	gone, err := s.store.DeleteSessionShares(ctx, f)
	if err != nil {
		return 0, err
	}
	s.ended(ctx, actor, action, gone, why)
	return len(gone), nil
}

// ended derruba quem usava os convites que já não existem e registra o fim.
func (s *Service) ended(ctx context.Context, actor cp.User, action string, gone []cp.SessionShare, why Reason) {
	for _, o := range gone {
		s.watching.cut(o.ID, why)
		s.over(ctx, actor, cp.DriveFilter{ShareID: o.ID}, why)
		s.audit.Audit(ctx, actor, action, o.SandboxID, fmt.Sprintf("sessão=%s com=%s motivo=%s", o.Session, s.person(ctx, o.UserID).Email, why.code()))
	}
}

// Leaving anota os convites e as ofertas que vão acabar com a saída de alguém do time,
// ou com o time, se userID é vazio: o banco os apaga junto. Depois que a saída valer,
// left os encerra para quem estava vendo e na auditoria.
func (s *Service) Leaving(ctx context.Context, teamID, userID string) (left func(context.Context)) {
	shares, err := s.store.SessionShares(ctx, cp.ShareFilter{})
	if err != nil { // a saída não espera por isto: Refresh derruba quem ficou
		s.log.WarnContext(ctx, "o fim dos convites do time não vai para a auditoria", "time", teamID, "erro", err)
	}
	handoffs, err := s.store.Handoffs(ctx, cp.HandoffFilter{})
	if err != nil {
		s.log.WarnContext(ctx, "o fim das ofertas do time não vai para a auditoria", "time", teamID, "erro", err)
	}
	stays := func(team, owner, guest string) bool {
		return team != teamID || userID != "" && userID != owner && userID != guest
	}
	shares = slices.DeleteFunc(shares, func(o cp.SessionShare) bool { return stays(o.TeamID, o.OwnerID, o.UserID) })
	handoffs = slices.DeleteFunc(handoffs, func(h cp.Handoff) bool { return stays(h.TeamID, h.OwnerID, h.UserID) })
	return func(ctx context.Context) {
		ctx, done := s.settle(ctx)
		defer done()
		s.ended(ctx, cp.Platform, "session.share_end", shares, Lost)
		s.handoffsEnded(ctx, handoffs, handoffLost)
	}
}

// access é um convite que vale agora.
type access struct {
	share   cp.SessionShare
	sandbox cp.Sandbox
	policy  cp.SharingPolicy
	owner   cp.User
	guest   cp.User
	until   time.Time
	// confirmed diz se a sandbox mostrou que a sessão do convite está aberta. Sem
	// contato com ela, o convite fica, mas não abre a tela.
	confirmed bool
	// suggests diz se o convite e a política deixam sugerir.
	suggests bool
	// drives diz se a política deixa a pessoa conduzir, e ownerHere, se o dono está com
	// a sessão aberta.
	drives, ownerHere bool
	// outdated diz que a sandbox não sabe ser conduzida, e driveEnd é o último controle
	// da sessão que o Relay viu acabar.
	outdated bool
	driveEnd protocol.DriveEnd
	// updating diz que o Relay é de uma versão anterior, e não sabe se a sandbox é.
	updating bool
	// noAttachments diz que a sandbox não sabe mostrar os anexos.
	noAttachments bool
	// ports são as portas abertas na sandbox agora.
	ports []int
}

func (a access) received() Received {
	return Received{ID: a.share.ID, SandboxTitle: cmp.Or(a.sandbox.Title, a.sandbox.ID), Session: a.share.Session, OwnerName: a.owner.Name, ExpiresAt: a.until, CanSuggest: a.suggests,
		CanSeeChanges: a.opens(cp.ShareChanges), CanSeeAttachments: a.opens(cp.ShareAttachments),
		PreviewPort: a.port(), PreviewUp: slices.Contains(a.ports, a.port())}
}

// check diz se o convite ainda vale. Um erro do tipo Reason é a recusa; outro,
// não deu para saber.
func (s *Service) check(ctx context.Context, look *lookup, o cp.SessionShare) (access, error) {
	sb, err := look.sandbox(ctx, o.SandboxID)
	if err != nil {
		return access{}, refusal(err, SessionEnded)
	}
	owner, err := look.user(ctx, sb.OwnerID)
	if err != nil {
		return access{}, refusal(err, Lost)
	}
	person, err := look.user(ctx, o.UserID)
	if err != nil {
		return access{}, refusal(err, Lost)
	}
	policy, err := look.policy(ctx, sb)
	if err != nil {
		return access{}, err
	}
	until := o.Until(policy)
	_, teams := cp.ShareTeam(sb, owner, person, o.TeamID, policy.OutsideTeam.Value)
	switch {
	case !s.now().Before(until):
		return access{}, Expired
	case sb.State != cp.StateRunning:
		return access{}, SessionEnded
	case sb.OwnerID != o.OwnerID: // quem convidou não manda mais nela
		return access{}, Lost
	case !policy.Watch.Value || !teams || cp.CheckOperator(owner) != nil || !canBeInvited(person, cp.WatchSession, sb.OwnerID, o.ByName):
		return access{}, Lost
	}
	got := access{share: o, sandbox: sb, policy: policy, owner: owner, guest: person, until: until, suggests: policy.Suggest.Value && cp.Can(person, cp.SuggestInput, o.Resource()),
		drives: policy.Drive.Value && o.TeamID != ""}
	live, err := look.live(ctx, sb.ID)
	if err != nil {
		s.log.WarnContext(ctx, "não foi possível confirmar uma sessão compartilhada", "sandbox", sb.ID, "erro", err)
	} else if live.Reported {
		born, exists := bornAt(live, o.Session)
		if !exists || !born.Equal(o.SessionCreatedAt) {
			return access{}, SessionEnded
		}
		got.confirmed, got.ownerHere = true, live.Terminals[o.Session] > 0
		got.outdated, got.driveEnd = !live.Drives && live.RelayDrives, live.DriveEnds[o.Session]
		got.updating = !live.Drives && !live.RelayDrives
	}
	got.noAttachments, got.ports = !takesAttachments(live), live.Ports
	return got, nil
}

// refusal troca "não existe" pela recusa.
func refusal(err error, why Reason) error {
	if errors.Is(err, cp.ErrNotFound) {
		return why
	}
	return err
}

// lookup lê cada pessoa, sandbox e time uma vez só: vale para uma passada.
type lookup struct {
	store     Store
	users     map[string]cp.User
	sandboxes map[string]cp.Sandbox
	teams     map[string]cp.TeamPolicy
	previews  bool
	org       *cp.Organization
	source    cp.LiveSource
	connected map[string]cp.LiveSandbox // nil até a primeira consulta que deu certo
}

func (s *Service) look() *lookup {
	return &lookup{store: s.store, source: s.live, users: map[string]cp.User{}, sandboxes: map[string]cp.Sandbox{}, teams: map[string]cp.TeamPolicy{}, previews: s.previews}
}

func once[T any](ctx context.Context, seen map[string]T, id string, read func(context.Context, string) (T, error)) (T, error) {
	if v, ok := seen[id]; ok {
		return v, nil
	}
	v, err := read(ctx, id)
	if err == nil {
		seen[id] = v
	}
	return v, err
}

func (l *lookup) user(ctx context.Context, id string) (cp.User, error) {
	return once(ctx, l.users, id, l.store.GetUser)
}

func (l *lookup) sandbox(ctx context.Context, id string) (cp.Sandbox, error) {
	return once(ctx, l.sandboxes, id, l.store.GetSandbox)
}

// live é o que a sandbox contou por último; o valor zero, se não está conectada.
func (l *lookup) live(ctx context.Context, id string) (cp.LiveSandbox, error) {
	if l.connected == nil {
		list, err := l.source.List(ctx)
		if err != nil {
			return cp.LiveSandbox{}, err
		}
		l.connected = map[string]cp.LiveSandbox{}
		for _, sb := range list {
			l.connected[sb.ID] = sb
		}
	}
	return l.connected[id], nil
}

// policy é a política da sandbox. Um time que não existe mais, ou vários, não
// têm como dizer o que deixam: nada se compartilha.
func (l *lookup) policy(ctx context.Context, sb cp.Sandbox) (cp.SharingPolicy, error) {
	if l.org == nil {
		org, err := l.store.Organization(ctx)
		if err != nil {
			return cp.SharingPolicy{}, err
		}
		l.org = &org
	}
	own, teams := cp.EffectiveSandbox(l.org.Policy.Sandbox, nil).Preview, []cp.Sharing{}
	for _, id := range sb.ShareTeams() {
		choice, err := once(ctx, l.teams, id, func(ctx context.Context, id string) (cp.TeamPolicy, error) {
			t, err := l.store.GetTeam(ctx, id)
			if errors.Is(err, cp.ErrNotFound) {
				return cp.TeamPolicy{Sharing: cp.Sharing{Watch: new(false), Handoff: new(false)}}, nil
			}
			return t.Policy, err
		})
		if err != nil {
			return cp.SharingPolicy{}, err
		}
		teams = append(teams, choice.Sharing)
		if own.Value {
			own = cp.EffectiveSandbox(l.org.Policy.Sandbox, &choice.Sandbox).Preview
		}
	}
	if !l.previews {
		own = cp.Toggle{Origin: cp.FromInstallation}
	}
	return cp.EffectiveSharing(l.org.Policy.Sharing, teams...).WithPreview(own), nil
}
