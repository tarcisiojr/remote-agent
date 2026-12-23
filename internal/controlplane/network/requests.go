package network

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/notify"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

const (
	// requestLife é quanto um pedido espera resposta.
	requestLife = 30 * 24 * time.Hour
	// requestKept é por quanto tempo a tela mostra a resposta. O pedido fica guardado pelo
	// prazo da auditoria.
	requestKept = 30 * 24 * time.Hour
	// maxPending é quantos pedidos uma pessoa deixa à espera.
	maxPending             = 20
	minReason, maxReason   = 10, 500
	maxNote                = 500
	defaultGrantDays       = 90
	dateFormat             = "02/01/2006"
	organizationWideAnswer = "liberado para toda a organização"
)

// GrantDays são os prazos de uma liberação, em dias.
var GrantDays = []int{7, 30, 90}

// Recusas de um pedido.
var (
	// ErrAlreadyOpen: o destino já está no teto do blueprint, e basta incluí-lo na lista.
	ErrAlreadyOpen = &Refusal{"network_host_available", "Este destino já está liberado. Se o blueprint tem uma lista, inclua-o nela."}
	// ErrOpenToTeam: o mesmo, no pedido de um time, que não tem lista.
	ErrOpenToTeam = &Refusal{"network_host_available", "Este destino já está liberado para o time. Se uma sandbox foi recusada nele, peça o nome completo nela, em Destinos recusados."}
	// ErrOutsideList: liberar não bastaria, porque a lista do blueprint o deixa de fora.
	ErrOutsideList = &Refusal{"network_outside_list", "A lista deste blueprint não inclui este destino. Fale com quem cuida dele."}
	// ErrRequestsFull: a pessoa tem pedidos demais à espera.
	ErrRequestsFull = &Refusal{"network_requests_full", fmt.Sprintf("Você já tem %d pedidos à espera. Retire algum ou aguarde a resposta.", maxPending)}
	// ErrAnswered: outra pessoa respondeu antes, ou o prazo passou.
	ErrAnswered = &Refusal{"network_request_answered", "Este pedido já foi respondido ou venceu."}
)

// Request é um pedido de liberação como a tela mostra.
type Request struct {
	ID          string `json:"id"`
	BlueprintID string `json:"blueprintId"`
	Blueprint   string `json:"blueprint"`
	// TeamID e Team vêm no lugar do blueprint se o pedido é para um time.
	TeamID string `json:"teamId,omitempty"`
	Team   string `json:"team,omitempty"`
	Host   string `json:"host"`
	// Internal diz que o nome leva à rede interna, pelo que o proxy recusou.
	Internal bool `json:"internal,omitempty"`
	// Reason e RequestedBy só vão a quem pediu e a quem decide.
	Reason      string `json:"reason,omitempty"`
	RequestedBy string `json:"requestedBy,omitempty"`
	Mine        bool   `json:"mine"`
	Status      string `json:"status"`
	// AcceptsUploads avisa que o destino recebe arquivos de qualquer pessoa.
	AcceptsUploads bool `json:"acceptsUploads,omitempty"`
	// OutsideList diz que a lista do blueprint não tem o destino: liberar não basta.
	OutsideList bool      `json:"outsideList,omitempty"`
	Note        string    `json:"note,omitempty"`
	DecidedBy   string    `json:"decidedBy,omitempty"`
	DecidedAt   time.Time `json:"decidedAt,omitzero"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

// Grant é um destino liberado só a um blueprint ou a um time.
type Grant struct {
	BlueprintID    string    `json:"blueprintId"`
	Blueprint      string    `json:"blueprint"`
	TeamID         string    `json:"teamId,omitempty"`
	Team           string    `json:"team,omitempty"`
	Host           string    `json:"host"`
	Reason         string    `json:"reason"`
	AcceptsUploads bool      `json:"acceptsUploads,omitempty"`
	OutsideList    bool      `json:"outsideList,omitempty"`
	CreatedBy      string    `json:"createdBy"`
	CreatedAt      time.Time `json:"createdAt"`
	// ExpiresAt falta se a liberação não tem prazo.
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
}

// NewRequest pede um destino para um blueprint ou para um time.
type NewRequest struct {
	BlueprintID string `json:"blueprintId,omitempty"`
	TeamID      string `json:"teamId,omitempty"`
	Host        string `json:"host"`
	Reason      string `json:"reason"`
	// SandboxID é a sandbox da pessoa em que o destino foi recusado, se o pedido parte dela.
	SandboxID string `json:"sandboxId,omitempty"`
}

// Approval diz por quanto tempo liberar. Sem Days, são 90 dias; não ter prazo precisa ser
// dito em Forever.
type Approval struct {
	Days    int    `json:"days"`
	Forever bool   `json:"forever"`
	Note    string `json:"note"`
}

func (a Approval) until(now time.Time) (time.Time, error) {
	if a.Forever {
		if a.Days != 0 {
			return time.Time{}, fmt.Errorf("%w: escolha um prazo ou nenhum", cp.ErrInvalidInput)
		}
		return time.Time{}, nil
	}
	days := cmp.Or(a.Days, defaultGrantDays)
	if !slices.Contains(GrantDays, days) {
		return time.Time{}, fmt.Errorf("%w: o prazo é de 7, 30 ou 90 dias", cp.ErrInvalidInput)
	}
	return now.AddDate(0, 0, days), nil
}

func cleanNote(raw string) (string, error) {
	note := strings.TrimSpace(raw)
	if utf8.RuneCountInString(note) > maxNote {
		return "", fmt.Errorf("%w: o recado tem até %d caracteres", cp.ErrInvalidInput, maxNote)
	}
	return note, nil
}

// asked confere se a pessoa pode pedir pelo blueprint ou time, e devolve o nome dele. edits
// diz que ela cuida da lista do blueprint.
func (s *Service) asked(ctx context.Context, user cp.User, of cp.NetworkTarget) (to audience, edits bool, err error) {
	if (of.BlueprintID == "") == (of.TeamID == "") {
		return to, false, fmt.Errorf("%w: diga para qual blueprint ou para qual time", cp.ErrInvalidInput)
	}
	if of.TeamID != "" {
		if err := cp.Authorize(user, cp.RequestTeamNetwork, cp.Resource{TeamID: of.TeamID}); err != nil {
			return to, false, err
		}
		t, err := s.store.GetTeam(ctx, of.TeamID)
		return audience{of, t.Name}, false, err
	}
	b, err := s.blueprint(ctx, user, of.BlueprintID)
	if err != nil {
		return to, false, err
	}
	return audience{of, b.Name}, cp.Can(user, cp.EditBlueprintNetwork, b.Resource()), cp.Authorize(user, cp.RequestNetworkHost, b.Resource())
}

// pointsInside diz se o proxy recusou o destino a alguma sandbox da pessoa porque o nome leva
// à rede interna e só um curinga o libera. Quem aprova vê isto: não basta a pessoa dizer, nem
// depende de ela dizer em qual sandbox foi.
func (s *Service) pointsInside(ctx context.Context, user cp.User, of cp.NetworkTarget, sandboxID, host string) (bool, error) {
	if sandboxID != "" {
		sb, err := s.ownSandbox(ctx, user, sandboxID)
		if err != nil {
			return false, err
		}
		if of.BlueprintID != "" && sb.Blueprint != of.BlueprintID || of.TeamID != "" && sb.TeamID != of.TeamID {
			return false, fmt.Errorf("%w: a sandbox não é deste blueprint ou time", cp.ErrInvalidInput)
		}
	}
	own, err := s.store.ListSandboxes(ctx, cp.OwnedBy(user.ID))
	if err != nil {
		return false, err
	}
	for _, sb := range own {
		if sb.Locked() {
			continue
		}
		blocks, err := s.store.SandboxBlocks(ctx, sb.ID)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(blocks, func(b cp.SandboxBlock) bool { return b.Host == host && b.Cause == protocol.CauseWildcard }) {
			return true, nil
		}
	}
	return false, nil
}

// Request pede a quem administra que as sandboxes do blueprint ou do time alcancem o
// destino. Se alguém já pediu, devolve o pedido que existe.
func (s *Service) Request(ctx context.Context, user cp.User, in NewRequest) (Request, error) {
	of := cp.NetworkTarget{BlueprintID: in.BlueprintID, TeamID: in.TeamID}
	to, edits, err := s.asked(ctx, user, of)
	if err != nil {
		return Request{}, err
	}
	host, err := cp.NormalizeHost(in.Host)
	if err != nil {
		return Request{}, err
	}
	reason := strings.TrimSpace(in.Reason)
	if n := utf8.RuneCountInString(reason); n < minReason || n > maxReason {
		return Request{}, fmt.Errorf("%w: diga para que serve, em %d a %d caracteres", cp.ErrInvalidInput, minReason, maxReason)
	}
	internal, err := s.pointsInside(ctx, user, of, in.SandboxID, host)
	if err != nil {
		return Request{}, err
	}
	r, err := s.targetReach(ctx, of)
	switch {
	case err != nil:
		return Request{}, err
	case r.named(host), !internal && cp.HostWithin(r.ceiling(), host):
		if of.TeamID != "" {
			return Request{}, ErrOpenToTeam
		}
		return Request{}, ErrAlreadyOpen
	case !r.listed(host) && !edits:
		return Request{}, ErrOutsideList
	}
	now := s.now().UTC()
	fresh := cp.NetworkRequest{ID: ids.New("nrq-"), BlueprintID: of.BlueprintID, TeamID: of.TeamID, Host: host, Internal: internal, Reason: reason, RequestedBy: user.ID, CreatedAt: now, ExpiresAt: now.Add(requestLife)}
	saved, err := s.store.CreateNetworkRequest(ctx, fresh, maxPending)
	switch {
	case errors.Is(err, cp.ErrTooManyRequests):
		return Request{}, ErrRequestsFull
	case errors.Is(err, cp.ErrNotInTeam): // saiu do time agora
		return Request{}, cp.ErrNotFound
	case err != nil:
		return Request{}, err
	}
	if saved.ID == fresh.ID {
		what := "acesso a " + host
		if internal {
			what = "o nome completo " + host + ", que leva à rede interna,"
		}
		s.audit.Audit(ctx, user, "network.request", host, to.String()+insideNote(internal))
		s.notifyManagers(ctx, fmt.Sprintf("*%s* pediu %s %s. Responda em Configurações > Rede.", notify.Plain(user.Name), what, to.in()), user.ID)
	}
	out := requestView(saved, user, to, r)
	if !out.Mine && !cp.Can(user, cp.ManageNetwork, cp.OrgWide) {
		out.Reason, out.RequestedBy = "", ""
	}
	return out, nil
}

// insideNote marca na auditoria o nome que leva à rede interna.
func insideNote(internal bool) string {
	if internal {
		return " (rede interna)"
	}
	return ""
}

func requestView(q cp.NetworkRequest, user cp.User, to audience, r reach) Request {
	out := Request{
		ID: q.ID, BlueprintID: q.BlueprintID, TeamID: q.TeamID, Host: q.Host, Internal: q.Internal, Reason: q.Reason, RequestedBy: q.RequestedByName,
		Mine: q.RequestedBy == user.ID, Status: q.Status, AcceptsUploads: AcceptsUploads(q.Host), OutsideList: !r.listed(q.Host),
		Note: q.Note, DecidedBy: q.DecidedBy, DecidedAt: q.DecidedAt, CreatedAt: q.CreatedAt, ExpiresAt: q.ExpiresAt,
	}
	out.Blueprint, out.Team = to.split()
	return out
}

// split é o nome no campo do blueprint ou no do time.
func (a audience) split() (blueprint, team string) {
	if a.TeamID != "" {
		return "", a.name
	}
	return a.name, ""
}

// Requests traz todos os pedidos a quem decide, e a cada pessoa os dela.
func (s *Service) Requests(ctx context.Context, user cp.User) ([]Request, error) {
	filter := cp.NetworkRequestFilter{Since: s.now().Add(-requestKept)}
	if !cp.Can(user, cp.ManageNetwork, cp.OrgWide) {
		filter.RequestedBy = user.ID
	}
	list, err := s.store.NetworkRequests(ctx, filter)
	if err != nil || len(list) == 0 {
		return []Request{}, err
	}
	names, err := s.names(ctx)
	if err != nil {
		return nil, err
	}
	lists, err := s.lists(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Request, 0, len(list))
	for _, q := range list {
		if q.TeamID != "" && !cp.Can(user, cp.ViewTeamNetwork, cp.Resource{TeamID: q.TeamID}) {
			continue // virou auditor: continua no time, e não vê os destinos dele
		}
		out = append(out, requestView(q, user, names.of(q.Target()), lists[q.BlueprintID]))
	}
	return out, nil
}

// Withdraw retira um pedido da própria pessoa que ainda espera.
func (s *Service) Withdraw(ctx context.Context, user cp.User, id string) error {
	list, err := s.store.NetworkRequests(ctx, cp.NetworkRequestFilter{ID: id, RequestedBy: user.ID})
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return cp.ErrNotFound
	}
	if err := s.store.DeleteNetworkRequest(ctx, id, user.ID); err != nil {
		return err
	}
	s.audit.Audit(ctx, user, "network.withdraw", list[0].Host, "")
	return nil
}

// pending devolve um pedido que ainda pode ser respondido, e para quem ele é.
func (s *Service) pending(ctx context.Context, user cp.User, id string) (cp.NetworkRequest, audience, error) {
	if err := cp.Authorize(user, cp.ManageNetwork, cp.OrgWide); err != nil {
		return cp.NetworkRequest{}, audience{}, err
	}
	list, err := s.store.NetworkRequests(ctx, cp.NetworkRequestFilter{ID: id})
	if err != nil {
		return cp.NetworkRequest{}, audience{}, err
	}
	if len(list) == 0 {
		return cp.NetworkRequest{}, audience{}, cp.ErrNotFound
	}
	q := list[0]
	if q.Status != cp.RequestPending || !s.now().Before(q.ExpiresAt) {
		return q, audience{}, ErrAnswered
	}
	names, err := s.names(ctx)
	if err != nil {
		return q, audience{}, err
	}
	if !names.exists(q.Target()) { // saiu do catálogo
		return q, audience{}, cp.ErrNotFound
	}
	return q, names.of(q.Target()), nil
}

func (s *Service) decide(ctx context.Context, id string, d cp.NetworkDecision) (cp.NetworkRequest, error) {
	q, err := s.store.DecideNetworkRequest(ctx, id, d)
	if errors.Is(err, cp.ErrConflict) {
		err = ErrAnswered
	}
	return q, err
}

// answered diz se a organização inteira já alcança o que o pedido quer: um nome completo que
// leva à rede interna não se resolve com um curinga.
func (o organization) answered(q cp.NetworkRequest) bool {
	if q.Internal {
		return slices.Contains(o.hosts, q.Host)
	}
	return cp.HostWithin(o.hosts, q.Host)
}

// Approve libera o destino só para o blueprint ou o time do pedido. A lista de um blueprint
// continua valendo: o que ela não inclui segue recusado.
func (s *Service) Approve(ctx context.Context, user cp.User, id string, in Approval) (Request, error) {
	q, to, err := s.pending(ctx, user, id)
	if err != nil {
		return Request{}, err
	}
	now := s.now().UTC()
	until, err := in.until(now)
	if err != nil {
		return Request{}, err
	}
	note, err := cleanNote(in.Note)
	if err != nil {
		return Request{}, err
	}
	r, err := s.targetReach(ctx, q.Target())
	if err != nil {
		return Request{}, err
	}
	d := cp.NetworkDecision{Status: cp.RequestApproved, By: user.Name, At: now, Note: note}
	detail, answer := organizationWideAnswer, fmt.Sprintf("%s foi liberado para toda a organização.", q.Host)
	if !r.org.answered(q) {
		if err := s.requireIdentity(ctx); err != nil {
			return Request{}, err
		}
		d.Grant = &cp.NetworkGrant{BlueprintID: q.BlueprintID, TeamID: q.TeamID, Host: q.Host, Reason: q.Reason, RequestedBy: q.RequestedBy, CreatedBy: user.Name, CreatedAt: now, ExpiresAt: until}
		detail = to.String() + ", " + untilText(until) + insideNote(q.Internal)
		answer = fmt.Sprintf("%s foi liberado %s, %s.", q.Host, to.in(), untilText(until))
	}
	if !r.listed(q.Host) {
		answer += " Falta quem cuida do blueprint incluir o destino na lista dele."
	}
	if q, err = s.decide(ctx, id, d); err != nil {
		return Request{}, err
	}
	s.audit.Audit(ctx, user, "network.approve", q.Host, detail)
	s.tell(ctx, q.Target(), q.RequestedBy, withNote(answer, note))
	return requestView(q, user, to, r), nil
}

func untilText(at time.Time) string {
	if at.IsZero() {
		return "sem prazo"
	}
	return "até " + at.Format(dateFormat)
}

func withNote(text, note string) string {
	if note != "" {
		text += "\nRecado: " + notify.Plain(note)
	}
	return text
}

// Rejection é o recado de uma recusa.
type Rejection struct {
	Note string `json:"note"`
}

// Reject recusa o pedido.
func (s *Service) Reject(ctx context.Context, user cp.User, id string, in Rejection) (Request, error) {
	q, to, err := s.pending(ctx, user, id)
	if err != nil {
		return Request{}, err
	}
	note, err := cleanNote(in.Note)
	if err != nil {
		return Request{}, err
	}
	r, err := s.listOf(ctx, q.BlueprintID)
	if err != nil {
		return Request{}, err
	}
	if q, err = s.decide(ctx, id, cp.NetworkDecision{Status: cp.RequestRejected, By: user.Name, At: s.now().UTC(), Note: note}); err != nil {
		return Request{}, err
	}
	s.audit.Audit(ctx, user, "network.reject", q.Host, to.String())
	s.tell(ctx, q.Target(), q.RequestedBy, withNote(fmt.Sprintf("O pedido de %s %s foi recusado.", q.Host, to.in()), note))
	return requestView(q, user, to, r), nil
}

// answerCovered responde aos pedidos que perderam o motivo: a organização inteira passou a
// alcançar o destino.
func (s *Service) answerCovered(ctx context.Context, by cp.User) error {
	list, err := s.store.NetworkRequests(ctx, cp.NetworkRequestFilter{Status: cp.RequestPending})
	if err != nil || len(list) == 0 {
		return err
	}
	org, err := s.organization(ctx)
	if errors.Is(err, ErrNotReady) { // a próxima rodada responde
		return nil
	}
	if err != nil {
		return err
	}
	for _, q := range list {
		if !org.answered(q) {
			continue
		}
		_, err := s.store.DecideNetworkRequest(ctx, q.ID, cp.NetworkDecision{Status: cp.RequestApproved, By: by.Name, At: s.now().UTC(), Note: organizationWideAnswer})
		if errors.Is(err, cp.ErrConflict) || errors.Is(err, cp.ErrNotFound) { // respondido ou retirado agora
			continue
		}
		if err != nil {
			return err
		}
		s.audit.Audit(ctx, by, "network.approve", q.Host, organizationWideAnswer)
		s.tell(ctx, q.Target(), q.RequestedBy, fmt.Sprintf("%s foi liberado para toda a organização.", q.Host))
	}
	return nil
}

// Grants traz as liberações em vigor.
func (s *Service) Grants(ctx context.Context, user cp.User) ([]Grant, error) {
	if err := cp.Authorize(user, cp.ManageNetwork, cp.OrgWide); err != nil {
		return nil, err
	}
	list, err := s.allGrants(ctx)
	if err != nil || len(list) == 0 {
		return []Grant{}, err
	}
	names, err := s.names(ctx)
	if err != nil {
		return nil, err
	}
	lists, err := s.lists(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Grant, 0, len(list))
	for _, g := range list {
		item := Grant{
			BlueprintID: g.BlueprintID, TeamID: g.TeamID, Host: g.Host, Reason: g.Reason, AcceptsUploads: AcceptsUploads(g.Host),
			OutsideList: !lists[g.BlueprintID].listed(g.Host), CreatedBy: g.CreatedBy, CreatedAt: g.CreatedAt, ExpiresAt: g.ExpiresAt,
		}
		item.Blueprint, item.Team = names.of(g.Target()).split()
		out = append(out, item)
	}
	return out, nil
}

// Revoke encerra uma liberação: as conexões abertas caem na próxima sincronia do proxy.
func (s *Service) Revoke(ctx context.Context, user cp.User, of cp.NetworkTarget, host string) error {
	if err := cp.Authorize(user, cp.ManageNetwork, cp.OrgWide); err != nil {
		return err
	}
	names, err := s.names(ctx)
	if err != nil {
		return err
	}
	if err := s.store.DeleteNetworkGrant(ctx, of, host); err != nil {
		return err
	}
	s.audit.Audit(ctx, user, "network.grant_revoke", host, names.of(of).String())
	return nil
}

// closed registra e avisa o fim das liberações de um destino que a organização fechou.
func (s *Service) closed(ctx context.Context, user cp.User, ended []cp.NetworkGrant) {
	if len(ended) == 0 {
		return
	}
	names, err := s.names(ctx)
	if err != nil { // sem os nomes, vai o ID
		s.log.WarnContext(ctx, "nomes dos blueprints e times não lidos", "erro", err)
	}
	for _, g := range ended {
		to := names.of(g.Target())
		s.audit.Audit(ctx, user, "network.grant_revoke", g.Host, to.String()+", fechado para toda a organização")
		s.tell(ctx, g.Target(), g.RequestedBy, fmt.Sprintf("%s foi fechado para toda a organização, inclusive %s.", g.Host, to.in()))
	}
}

// tell avisa quem pediu, se ela ainda pode saber: quem saiu do time não ouve mais dele. Diz se
// avisou.
func (s *Service) tell(ctx context.Context, of cp.NetworkTarget, userID, text string) bool {
	if !s.stillThere(ctx, of, userID) {
		return false
	}
	s.notify(userID, text)
	return true
}

func (s *Service) notify(userID, text string) {
	if s.Notify != nil && userID != "" {
		s.Notify(userID, text)
	}
}

// notifyManagers avisa quem decide, menos a pessoa except.
func (s *Service) notifyManagers(ctx context.Context, text, except string) {
	people, err := s.store.ListUsers(ctx)
	if err != nil { // o aviso é um extra: a tela mostra o mesmo
		s.log.WarnContext(ctx, "quem administra não foi avisado", "erro", err)
	}
	for _, p := range people {
		if p.ID != except && !p.Disabled && cp.Can(p, cp.ManageNetwork, cp.OrgWide) {
			s.notify(p.ID, text)
		}
	}
}
