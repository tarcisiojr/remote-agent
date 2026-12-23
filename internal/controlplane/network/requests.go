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
)

const (
	// requestLife é quanto um pedido espera resposta.
	requestLife = 30 * 24 * time.Hour
	// requestKept é por quanto tempo quem pediu ainda vê a resposta.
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
	Host        string `json:"host"`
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

// Grant é um destino liberado só a um blueprint.
type Grant struct {
	BlueprintID    string    `json:"blueprintId"`
	Blueprint      string    `json:"blueprint"`
	Host           string    `json:"host"`
	Reason         string    `json:"reason"`
	AcceptsUploads bool      `json:"acceptsUploads,omitempty"`
	OutsideList    bool      `json:"outsideList,omitempty"`
	CreatedBy      string    `json:"createdBy"`
	CreatedAt      time.Time `json:"createdAt"`
	// ExpiresAt falta se a liberação não tem prazo.
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
}

// NewRequest pede um destino para um blueprint.
type NewRequest struct {
	BlueprintID string `json:"blueprintId"`
	Host        string `json:"host"`
	Reason      string `json:"reason"`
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

// Request pede a quem administra que as sandboxes do blueprint alcancem o destino. Se
// alguém já pediu, devolve o pedido que existe.
func (s *Service) Request(ctx context.Context, user cp.User, in NewRequest) (Request, error) {
	b, err := s.blueprint(ctx, user, in.BlueprintID)
	if err != nil {
		return Request{}, err
	}
	if err := cp.Authorize(user, cp.RequestNetworkHost, b.Resource()); err != nil {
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
	r, err := s.blueprintReach(ctx, b.ID)
	switch {
	case err != nil:
		return Request{}, err
	case cp.HostWithin(r.ceiling(), host):
		return Request{}, ErrAlreadyOpen
	case !r.listed(host) && !cp.Can(user, cp.EditBlueprintNetwork, b.Resource()):
		return Request{}, ErrOutsideList
	}
	now := s.now().UTC()
	fresh := cp.NetworkRequest{ID: ids.New("nrq-"), BlueprintID: b.ID, Host: host, Reason: reason, RequestedBy: user.ID, CreatedAt: now, ExpiresAt: now.Add(requestLife)}
	saved, err := s.store.CreateNetworkRequest(ctx, fresh, maxPending)
	if errors.Is(err, cp.ErrTooManyRequests) {
		return Request{}, ErrRequestsFull
	}
	if err != nil {
		return Request{}, err
	}
	if saved.ID == fresh.ID {
		s.audit.Audit(ctx, user, "network.request", host, "blueprint "+b.Name)
		s.notifyManagers(ctx, fmt.Sprintf("*%s* pediu acesso a %s no blueprint %s. Responda em Configurações > Rede.", notify.Plain(user.Name), host, notify.Plain(b.Name)), user.ID)
	}
	out := requestView(saved, user, b.Name, r)
	if !out.Mine && !cp.Can(user, cp.ManageNetwork, cp.OrgWide) {
		out.Reason, out.RequestedBy = "", ""
	}
	return out, nil
}

func requestView(q cp.NetworkRequest, user cp.User, blueprint string, r reach) Request {
	return Request{
		ID: q.ID, BlueprintID: q.BlueprintID, Blueprint: blueprint, Host: q.Host, Reason: q.Reason, RequestedBy: q.RequestedByName,
		Mine: q.RequestedBy == user.ID, Status: q.Status, AcceptsUploads: AcceptsUploads(q.Host), OutsideList: !r.listed(q.Host),
		Note: q.Note, DecidedBy: q.DecidedBy, DecidedAt: q.DecidedAt, CreatedAt: q.CreatedAt, ExpiresAt: q.ExpiresAt,
	}
}

// Requests traz todos os pedidos a quem decide, e a cada pessoa os dela.
func (s *Service) Requests(ctx context.Context, user cp.User) ([]Request, error) {
	filter := cp.NetworkRequestFilter{}
	if !cp.Can(user, cp.ManageNetwork, cp.OrgWide) {
		filter.RequestedBy = user.ID
	}
	list, err := s.store.NetworkRequests(ctx, filter)
	if err != nil || len(list) == 0 {
		return []Request{}, err
	}
	names, err := s.blueprintNames(ctx)
	if err != nil {
		return nil, err
	}
	lists, err := s.lists(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Request, 0, len(list))
	for _, q := range list {
		out = append(out, requestView(q, user, names.of(q.BlueprintID), lists[q.BlueprintID]))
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

// pending devolve um pedido que ainda pode ser respondido, e o nome do blueprint dele.
func (s *Service) pending(ctx context.Context, user cp.User, id string) (cp.NetworkRequest, string, error) {
	if err := cp.Authorize(user, cp.ManageNetwork, cp.OrgWide); err != nil {
		return cp.NetworkRequest{}, "", err
	}
	list, err := s.store.NetworkRequests(ctx, cp.NetworkRequestFilter{ID: id})
	if err != nil {
		return cp.NetworkRequest{}, "", err
	}
	if len(list) == 0 {
		return cp.NetworkRequest{}, "", cp.ErrNotFound
	}
	q := list[0]
	if q.Status != cp.RequestPending || !s.now().Before(q.ExpiresAt) {
		return q, "", ErrAnswered
	}
	names, err := s.blueprintNames(ctx)
	if err != nil {
		return q, "", err
	}
	if _, ok := names[q.BlueprintID]; !ok { // saiu do catálogo
		return q, "", cp.ErrNotFound
	}
	return q, names.of(q.BlueprintID), nil
}

func (s *Service) decide(ctx context.Context, id string, d cp.NetworkDecision) (cp.NetworkRequest, error) {
	q, err := s.store.DecideNetworkRequest(ctx, id, d)
	if errors.Is(err, cp.ErrConflict) {
		err = ErrAnswered
	}
	return q, err
}

// Approve libera o destino só para o blueprint do pedido. A lista dele continua valendo: o
// que ela não inclui segue recusado.
func (s *Service) Approve(ctx context.Context, user cp.User, id string, in Approval) (Request, error) {
	q, name, err := s.pending(ctx, user, id)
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
	r, err := s.blueprintReach(ctx, q.BlueprintID)
	if err != nil {
		return Request{}, err
	}
	d := cp.NetworkDecision{Status: cp.RequestApproved, By: user.Name, At: now, Note: note}
	detail, answer := organizationWideAnswer, fmt.Sprintf("%s foi liberado para toda a organização.", q.Host)
	if !cp.HostWithin(r.org.hosts, q.Host) {
		if err := s.requireIdentity(ctx); err != nil {
			return Request{}, err
		}
		d.Grant = &cp.NetworkGrant{BlueprintID: q.BlueprintID, Host: q.Host, Reason: q.Reason, RequestedBy: q.RequestedBy, CreatedBy: user.Name, CreatedAt: now, ExpiresAt: until}
		detail = "blueprint " + name + ", " + untilText(until)
		answer = fmt.Sprintf("%s foi liberado no blueprint %s, %s.", q.Host, notify.Plain(name), untilText(until))
	}
	if !r.listed(q.Host) {
		answer += " Falta quem cuida do blueprint incluir o destino na lista dele."
	}
	if q, err = s.decide(ctx, id, d); err != nil {
		return Request{}, err
	}
	s.audit.Audit(ctx, user, "network.approve", q.Host, detail)
	s.notify(q.RequestedBy, withNote(answer, note))
	return requestView(q, user, name, r), nil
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
	q, name, err := s.pending(ctx, user, id)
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
	s.audit.Audit(ctx, user, "network.reject", q.Host, "blueprint "+name)
	s.notify(q.RequestedBy, withNote(fmt.Sprintf("O pedido de %s no blueprint %s foi recusado.", q.Host, notify.Plain(name)), note))
	return requestView(q, user, name, r), nil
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
		if !cp.HostWithin(org.hosts, q.Host) {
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
		s.notify(q.RequestedBy, fmt.Sprintf("%s foi liberado para toda a organização.", q.Host))
	}
	return nil
}

// Grants traz as liberações em vigor.
func (s *Service) Grants(ctx context.Context, user cp.User) ([]Grant, error) {
	if err := cp.Authorize(user, cp.ManageNetwork, cp.OrgWide); err != nil {
		return nil, err
	}
	list, err := s.store.NetworkGrants(ctx, "")
	if err != nil || len(list) == 0 {
		return []Grant{}, err
	}
	names, err := s.blueprintNames(ctx)
	if err != nil {
		return nil, err
	}
	lists, err := s.lists(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Grant, 0, len(list))
	for _, g := range list {
		if !g.Active(s.now()) {
			continue
		}
		out = append(out, Grant{
			BlueprintID: g.BlueprintID, Blueprint: names.of(g.BlueprintID), Host: g.Host, Reason: g.Reason, AcceptsUploads: AcceptsUploads(g.Host),
			OutsideList: !lists[g.BlueprintID].listed(g.Host), CreatedBy: g.CreatedBy, CreatedAt: g.CreatedAt, ExpiresAt: g.ExpiresAt,
		})
	}
	return out, nil
}

// Revoke encerra uma liberação: as conexões abertas caem na próxima sincronia do proxy.
func (s *Service) Revoke(ctx context.Context, user cp.User, blueprintID, host string) error {
	if err := cp.Authorize(user, cp.ManageNetwork, cp.OrgWide); err != nil {
		return err
	}
	names, err := s.blueprintNames(ctx)
	if err != nil {
		return err
	}
	if err := s.store.DeleteNetworkGrant(ctx, blueprintID, host); err != nil {
		return err
	}
	s.audit.Audit(ctx, user, "network.grant_revoke", host, "blueprint "+names.of(blueprintID))
	return nil
}

// closed registra e avisa o fim das liberações de um destino que a organização fechou.
func (s *Service) closed(ctx context.Context, user cp.User, ended []cp.NetworkGrant) {
	if len(ended) == 0 {
		return
	}
	names, err := s.blueprintNames(ctx)
	if err != nil { // sem os nomes, vai o ID
		s.log.WarnContext(ctx, "nomes dos blueprints não lidos", "erro", err)
	}
	for _, g := range ended {
		s.audit.Audit(ctx, user, "network.grant_revoke", g.Host, "blueprint "+names.of(g.BlueprintID)+", fechado para toda a organização")
		s.notify(g.RequestedBy, fmt.Sprintf("%s foi fechado para toda a organização, inclusive no blueprint %s.", g.Host, notify.Plain(names.of(g.BlueprintID))))
	}
}

// blueprintNames são os nomes por ID.
type blueprintNames map[string]string

func (n blueprintNames) of(id string) string { return cmp.Or(n[id], id) }

func (s *Service) blueprintNames(ctx context.Context) (blueprintNames, error) {
	list, err := s.AllBlueprints(ctx)
	out := blueprintNames{}
	for _, b := range list {
		out[b.ID] = b.Name
	}
	return out, err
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
