package sharing

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// Este arquivo cuida das sugestões: quem acompanha escreve, e o texto só chega ao
// agente se o dono da sessão o aceitar.

// Limites e prazos das sugestões.
var suggestionLimits = cp.SuggestionLimits{PendingPerShare: 3, PendingPerSession: 10, PerHour: 20}

const (
	suggestionLife = 30 * time.Minute
	// deliverFor é quanto se espera a sandbox digitar: mais que o Relay espera.
	deliverFor = 20 * time.Second
	// stuckAfter é quando uma entrega que não terminou, como a de um control plane que
	// caiu, passa a ser desconhecida.
	stuckAfter = time.Minute
	// answeredFor é quanto a resposta fica à vista de quem sugeriu.
	answeredFor = 24 * time.Hour
	// noticeEvery é o intervalo entre dois avisos ao dono sobre a mesma sessão.
	noticeEvery = 5 * time.Minute
)

// Situações de uma sugestão no banco.
var (
	waiting    = cp.SuggestionStatus{State: cp.SuggestionPending}
	delivering = cp.SuggestionStatus{State: cp.SuggestionAccepted, Delivery: cp.DeliverySending}
	withdrawn  = cp.SuggestionStatus{State: cp.SuggestionWithdrawn}
)

// Refusal é um pedido que não dá para atender agora. Code é estável, e a interface
// decide por ele.
type Refusal struct{ Code, Message string }

func (r *Refusal) Error() string { return r.Message }

// Códigos de Refusal, além dos que o agentd dá em protocol.
const (
	SuggestNotAllowed  = "suggest_not_allowed"
	TooManySuggestions = "too_many_suggestions"
	SuggestionRepeated = "suggestion_repeated"
	SuggestionChanged  = "suggestion_changed"
	SuggestionAnswered = "suggestion_answered"
	SuggestionExpired  = "suggestion_expired"
	SessionUnconfirmed = "session_unconfirmed"
)

var refusals = map[string]string{
	SuggestNotAllowed:  "este convite é só para ver a sessão",
	TooManySuggestions: "há sugestões demais; espere a resposta das que já enviou",
	SuggestionRepeated: "esta sugestão já espera resposta",
	SuggestionChanged:  "a sugestão não é a que você viu; confira o texto de novo",
	SuggestionAnswered: "esta sugestão já foi respondida",
	SuggestionExpired:  "esta sugestão venceu",
	SessionUnconfirmed: "a sandbox não está respondendo; tente de novo em instantes",

	protocol.ErrCodeAgentBusy:    "o agente está trabalhando; aceite quando ele parar",
	protocol.ErrCodeAgentWaiting: "o agente espera uma resposta sua no terminal; responda antes",
	protocol.ErrCodeAgentUnknown: "não dá para saber se este agente está pronto para receber texto; copie e cole no terminal",
	protocol.ErrCodeDraft:        "você digitou algo no terminal; apague ou envie antes",
}

func refuse(code string) error { return &Refusal{code, refusals[code]} }

// Suggestion é a sugestão como o dono e quem a escreveu a veem.
type Suggestion struct {
	ID string `json:"id"`
	// Name é quem sugeriu.
	Name string `json:"name"`
	// Text é a linha inteira que o agente recebe. Digest a identifica: quem aceita o
	// devolve, e um texto diferente do que viu é recusado.
	Text       string                `json:"text"`
	Digest     string                `json:"digest"`
	State      cp.SuggestionState    `json:"state"`
	Delivery   cp.SuggestionDelivery `json:"delivery,omitempty"`
	CreatedAt  time.Time             `json:"createdAt"`
	ExpiresAt  time.Time             `json:"expiresAt"`
	AnsweredAt *time.Time            `json:"answeredAt,omitempty"`
}

func (s *Service) suggestion(o cp.Suggestion, name string) Suggestion {
	if o.State == cp.SuggestionPending && !o.ExpiresAt.After(s.now()) {
		o.State, o.AnsweredAt = cp.SuggestionExpired, &o.ExpiresAt
	}
	return Suggestion{ID: o.ID, Name: name, Text: o.Text, Digest: o.Digest, State: o.State, Delivery: o.Delivery, CreatedAt: o.CreatedAt, ExpiresAt: o.ExpiresAt, AnsweredAt: o.AnsweredAt}
}

// auditSuggestion registra o que houve com uma sugestão. O texto fica de fora, e o
// digest também: de um texto curto, ele deixa adivinhar.
func (s *Service) auditSuggestion(ctx context.Context, actor cp.User, action string, a access, o cp.Suggestion, more string) {
	s.audit.Audit(ctx, actor, action, a.share.SandboxID,
		fmt.Sprintf("sessão=%s sugestão=%s de=%s tamanho=%d%s", a.share.Session, o.ID, a.guest.Email, utf8.RuneCountInString(o.Text), more))
}

// Suggest guarda o texto de quem acompanha a sessão, à espera do dono.
func (s *Service) Suggest(ctx context.Context, user cp.User, shareID, text string) (Suggestion, error) {
	got, err := s.usable(ctx, user, shareID)
	switch {
	case errors.Is(err, Unavailable):
		return Suggestion{}, refuse(SessionUnconfirmed)
	case err != nil:
		return Suggestion{}, err
	case !got.suggests:
		return Suggestion{}, refuse(SuggestNotAllowed)
	}
	line, digest, err := cp.SuggestionLine(got.guest.Name, text)
	if err != nil {
		return Suggestion{}, err
	}
	now := s.now().UTC().Truncate(time.Microsecond) // como o banco guarda
	o := cp.Suggestion{
		ID: ids.New("sug"), ShareID: got.share.ID, SessionCreatedAt: got.share.SessionCreatedAt, Text: line, Digest: digest,
		State: cp.SuggestionPending, CreatedAt: now, ExpiresAt: now.Add(suggestionLife),
	}
	if got.until.Before(o.ExpiresAt) {
		o.ExpiresAt = got.until
	}
	switch err := s.store.PutSuggestion(ctx, o, suggestionLimits); {
	case errors.Is(err, cp.ErrTooManySuggestions):
		return Suggestion{}, refuse(TooManySuggestions)
	case errors.Is(err, cp.ErrSuggestionRepeated):
		return Suggestion{}, refuse(SuggestionRepeated)
	case err != nil:
		return Suggestion{}, err
	}
	s.auditSuggestion(ctx, user, "session.suggest", got, o, "")
	if s.notices.due(got.share, now) {
		s.audit.NotifySuggestion(ctx, got.guest, got.sandbox, got.share.Session)
	}
	return s.suggestion(o, got.guest.Name), nil
}

// Suggested são as sugestões que a própria pessoa fez pelo convite.
func (s *Service) Suggested(ctx context.Context, user cp.User, shareID string) ([]Suggestion, error) {
	got, err := s.invited(ctx, user, shareID)
	if err != nil {
		return nil, err
	}
	list, err := s.store.Suggestions(ctx, cp.SuggestionFilter{ShareID: got.share.ID})
	out := make([]Suggestion, len(list))
	for i, o := range list {
		out[i] = s.suggestion(o, got.guest.Name)
	}
	return out, err
}

// Withdraw retira a sugestão de quem a fez, enquanto ela espera.
func (s *Service) Withdraw(ctx context.Context, user cp.User, shareID, id string) error {
	got, err := s.invited(ctx, user, shareID)
	if err != nil {
		return err
	}
	o, err := s.one(ctx, cp.SuggestionFilter{ID: id, ShareID: got.share.ID})
	if err != nil {
		return err
	}
	if _, err := s.move(ctx, o, "", waiting, withdrawn); err != nil {
		return err
	}
	s.auditSuggestion(ctx, user, "session.suggest_withdraw", got, o, "")
	return nil
}

// Acceptance é o aceite do dono.
type Acceptance struct {
	// Digest é o do texto que ele leu.
	Digest string `json:"digest"`
	// LineEmpty é a palavra dele de que a linha do terminal está vazia.
	LineEmpty bool `json:"lineEmpty,omitempty"`
	// Copied diz que ele levou o texto para colar: nada é digitado.
	Copied bool `json:"copied,omitempty"`
}

// Accept manda a sugestão ao agente e diz o que houve com ela. Uma sugestão é
// digitada uma vez só, e só por um aceite.
func (s *Service) Accept(ctx context.Context, user cp.User, sandboxID, id string, yes Acceptance) (Suggestion, error) {
	got, o, err := s.answerable(ctx, user, sandboxID, id)
	switch {
	case err != nil:
		return Suggestion{}, err
	case yes.Digest != o.Digest:
		return Suggestion{}, refuse(SuggestionChanged)
	case !got.suggests:
		return Suggestion{}, refuse(SuggestNotAllowed)
	}
	if yes.Copied {
		return s.accepted(ctx, user, got, o, waiting, cp.DeliveryCopied)
	}
	if !got.confirmed {
		return Suggestion{}, refuse(SessionUnconfirmed)
	}
	if o, err = s.move(ctx, o, yes.Digest, waiting, delivering); err != nil {
		return Suggestion{}, err
	}
	// Daqui em diante, o dono fechar a página não deixa a entrega pela metade.
	ctx = context.WithoutCancel(ctx)
	// Quem perdeu o acesso entre a conferência e a reserva não foi visto por ela.
	if again, _, err := s.answerable(ctx, user, sandboxID, id); err != nil || !again.suggests || !again.confirmed {
		back := waiting
		if err == nil && !again.suggests {
			back, err = withdrawn, refuse(SuggestNotAllowed)
		}
		s.giveBack(ctx, o, back)
		return Suggestion{}, cmp.Or(err, refuse(SessionUnconfirmed))
	}
	typing, done := context.WithTimeout(ctx, deliverFor)
	delivery, err := s.typist.SuggestInput(typing, sandboxID, got.share.Session, o.SessionCreatedAt, o.Text, yes.LineEmpty)
	done()
	if no, ok := errors.AsType[*cp.NotTypedError](err); ok {
		s.giveBack(ctx, o, waiting)
		if no.Code == protocol.ErrCodeSessionNotFound {
			return Suggestion{}, cp.ErrNotFound
		}
		return Suggestion{}, refuse(no.Code)
	}
	if err != nil || delivery != cp.DeliverySent && delivery != cp.DeliveryUnsent {
		// O erro pode trazer o que a sandbox disse: só o tipo dele vai para o registro.
		s.log.WarnContext(ctx, "não se sabe se a sugestão chegou", "sandbox", sandboxID, "sugestão", o.ID, "erro", fmt.Sprintf("%T", err))
		delivery = cp.DeliveryUnknown
	}
	return s.accepted(ctx, user, got, o, delivering, delivery)
}

// accepted guarda o que houve com a sugestão aceita. Se o texto já foi, o aceite vale
// mesmo que o convite tenha acabado no meio e levado a sugestão.
func (s *Service) accepted(ctx context.Context, user cp.User, a access, o cp.Suggestion, from cp.SuggestionStatus, delivery cp.SuggestionDelivery) (Suggestion, error) {
	ctx, done := s.settle(ctx)
	defer done()
	moved, err := s.move(ctx, o, "", from, cp.SuggestionStatus{State: cp.SuggestionAccepted, Delivery: delivery})
	switch {
	case err == nil:
		o = moved
	case from == waiting:
		return Suggestion{}, err
	default:
		s.log.WarnContext(ctx, "a entrega de uma sugestão não foi guardada", "sugestão", o.ID, "erro", err)
		o.Delivery = delivery
	}
	s.auditSuggestion(ctx, user, "session.suggest_accept", a, o, " entrega="+string(delivery))
	return s.suggestion(o, a.guest.Name), nil
}

// giveBack desfaz a reserva de uma sugestão que não foi digitada. Se não der, ela
// vira desconhecida em stuckAfter, e nunca é repetida.
func (s *Service) giveBack(ctx context.Context, o cp.Suggestion, to cp.SuggestionStatus) {
	ctx, done := s.settle(ctx)
	defer done()
	if _, err := s.store.MoveSuggestion(ctx, o.ID, "", delivering, to, s.now()); err != nil && !errors.Is(err, cp.ErrConflict) {
		s.log.WarnContext(ctx, "uma sugestão não digitada ficou como aceita", "sugestão", o.ID, "erro", err)
	}
}

// Refuse recusa a sugestão.
func (s *Service) Refuse(ctx context.Context, user cp.User, sandboxID, id string) error {
	got, o, err := s.answerable(ctx, user, sandboxID, id)
	if err != nil {
		return err
	}
	if _, err := s.move(ctx, o, "", waiting, cp.SuggestionStatus{State: cp.SuggestionRefused}); err != nil {
		return err
	}
	s.auditSuggestion(ctx, user, "session.suggest_refuse", got, o, "")
	return nil
}

// answerable acha a sugestão e o convite dela, se user é o dono da sandbox e os dois
// ainda valem.
func (s *Service) answerable(ctx context.Context, user cp.User, sandboxID, id string) (access, cp.Suggestion, error) {
	look := s.look()
	if _, _, err := s.owned(ctx, look, user, cp.ShareSession, sandboxID); err != nil {
		return access{}, cp.Suggestion{}, err
	}
	o, err := s.one(ctx, cp.SuggestionFilter{ID: id, SandboxID: sandboxID})
	if err != nil {
		return access{}, cp.Suggestion{}, err
	}
	shares, err := s.store.SessionShares(ctx, cp.ShareFilter{ID: o.ShareID})
	if err != nil {
		return access{}, cp.Suggestion{}, err
	}
	if len(shares) != 1 || !shares[0].SessionCreatedAt.Equal(o.SessionCreatedAt) {
		return access{}, cp.Suggestion{}, cp.ErrNotFound
	}
	got, err := s.check(ctx, look, shares[0])
	if _, refused := errors.AsType[Reason](err); refused {
		err = cp.ErrNotFound
	}
	return got, o, err
}

func (s *Service) one(ctx context.Context, f cp.SuggestionFilter) (cp.Suggestion, error) {
	list, err := s.store.Suggestions(ctx, f)
	if err == nil && (f.ID == "" || len(list) != 1) {
		err = cp.ErrNotFound
	}
	if err != nil {
		return cp.Suggestion{}, err
	}
	return list[0], nil
}

// move muda a situação da sugestão. Se outra pessoa respondeu antes, ou se ela
// venceu, diz qual das duas.
func (s *Service) move(ctx context.Context, o cp.Suggestion, digest string, from, to cp.SuggestionStatus) (cp.Suggestion, error) {
	moved, err := s.store.MoveSuggestion(ctx, o.ID, digest, from, to, s.now().UTC().Truncate(time.Microsecond))
	if !errors.Is(err, cp.ErrConflict) {
		return moved, err
	}
	if o, err = s.one(ctx, cp.SuggestionFilter{ID: o.ID}); err != nil {
		return cp.Suggestion{}, err
	}
	if s.suggestion(o, "").State == cp.SuggestionExpired {
		return cp.Suggestion{}, refuse(SuggestionExpired)
	}
	return cp.Suggestion{}, refuse(SuggestionAnswered)
}

// pending são as sugestões da sessão que o dono pode responder agora, da mais antiga
// para a mais nova. names diz quem fez cada convite que ainda deixa sugerir.
func (s *Service) pending(ctx context.Context, sandboxID, session string, names map[string]string) ([]Suggestion, error) {
	list, err := s.store.Suggestions(ctx, cp.SuggestionFilter{SandboxID: sandboxID, Session: session})
	out := []Suggestion{}
	for _, o := range list {
		name, ok := names[o.ShareID]
		if v := s.suggestion(o, name); ok && v.State == cp.SuggestionPending {
			out = append(out, v)
		}
	}
	return out, err
}

// dropSuggestions retira as que esperam num convite que não deixa mais sugerir, ou que
// passou a ser de outra sessão.
func (s *Service) dropSuggestions(ctx context.Context, a access, list []cp.Suggestion) error {
	var failed error
	for _, o := range list {
		if o.ShareID != a.share.ID || o.State != cp.SuggestionPending || a.suggests && o.SessionCreatedAt.Equal(a.share.SessionCreatedAt) {
			continue
		}
		switch _, err := s.store.MoveSuggestion(ctx, o.ID, "", waiting, withdrawn, s.now()); {
		case err == nil:
			s.auditSuggestion(ctx, cp.Platform, "session.suggest_withdraw", a, o, "")
		case !errors.Is(err, cp.ErrConflict): // já respondida, ou vencida
			failed = err
		}
	}
	return failed
}

// sweepSuggestions vence, dá por desconhecidas e apaga as que o tempo alcançou.
func (s *Service) sweepSuggestions(ctx context.Context) error {
	now := s.now()
	return s.store.SweepSuggestions(ctx, now, now.Add(-stuckAfter), now.Add(-answeredFor))
}

// notices lembra quando o dono foi avisado de cada sessão. O valor zero está pronto
// para uso.
type notices struct {
	mu   sync.Mutex
	sent map[[2]string]time.Time
}

// due diz se cabe um aviso agora, e o conta.
func (n *notices) due(o cp.SessionShare, now time.Time) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for k, at := range n.sent {
		if now.Sub(at) >= noticeEvery {
			delete(n.sent, k)
		}
	}
	key := [2]string{o.SandboxID, o.Session}
	if _, recent := n.sent[key]; recent {
		return false
	}
	if n.sent == nil {
		n.sent = map[[2]string]time.Time{}
	}
	n.sent[key] = now
	return true
}

// allowedNames junta o nome de quem fez cada convite que deixa sugerir.
func allowedNames(list []access) map[string]string {
	out := map[string]string{}
	for _, a := range list {
		if a.suggests {
			out[a.share.ID] = a.guest.Name
		}
	}
	return out
}
