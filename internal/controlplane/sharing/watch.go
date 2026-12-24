package sharing

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
)

// Quantos veem uma sessão ao mesmo tempo, e quantas janelas cada pessoa abre.
const (
	maxWatching = 10
	maxWindows  = 3
	// maxReads é quanto cada pessoa lê ao mesmo tempo, entre mudanças e anexos.
	maxReads = 6
)

// checkEvery é de quanto em quanto tempo todo convite é conferido, também sem
// ninguém avisar que algo mudou. grace é quanto uma conexão dura sem que o banco
// responda.
const (
	checkEvery = 15 * time.Second
	grace      = time.Minute
)

// Reason é por que um acesso acabou, como quem acompanhava o lê.
type Reason string

// Motivos.
const (
	Revoked      Reason = "O dono parou de compartilhar a sessão."
	Expired      Reason = "O prazo para acompanhar a sessão acabou."
	SessionEnded Reason = "A sessão foi encerrada."
	Lost         Reason = "Você não pode mais acompanhar esta sessão."
	SignedOut    Reason = "Seu login terminou."
	Unavailable  Reason = "Não foi possível confirmar o seu acesso. Tente de novo."
	// NotTold é de quem não recebeu o aviso da gravação: sem ele, a pessoa não vê a sessão.
	NotTold Reason = "A sessão passou a ser gravada, e não foi possível avisar você. Abra de novo para continuar."
	// OldPage é de quem tem a página aberta desde antes de haver o aviso.
	OldPage Reason = "Esta sessão está sendo gravada, e esta página é antiga demais para avisar disso. Recarregue a página para continuar."
)

// Motivos de não abrir mais uma tela.
var (
	TooManyWindows = Reason(fmt.Sprintf("Você já acompanha esta sessão em %d janelas. Feche uma delas.", maxWindows))
	Full           = Reason(fmt.Sprintf("Já há %d pessoas acompanhando esta sessão.", maxWatching))
)

// Error faz do motivo a causa do fim de uma conexão.
func (r Reason) Error() string { return string(r) }

// code é o motivo na auditoria.
func (r Reason) code() string {
	if r.OnlyControl() {
		return controlCodes[r]
	}
	if r == PartOff {
		return "permissão retirada"
	}
	return map[Reason]string{
		Revoked: "revogado", Expired: "prazo", SessionEnded: "sessão encerrada", Lost: "acesso ou política", SignedOut: "login encerrado", Unavailable: "sem confirmação",
		TooManyWindows: "janelas demais", Full: "gente demais", TooManyReads: "leituras demais", NotTold: "sem o aviso da gravação", OldPage: "página sem o aviso da gravação",
	}[r]
}

// Watch é uma conexão de quem acompanha: a da tela ou, com part, a leitura de uma parte do
// convite ou a visita ao preview. O contexto dela acaba quando o acesso acaba, e a causa é o
// Reason.
type Watch struct {
	context.Context
	Received
	SandboxID string
	// Opened registra que a pessoa começou a ver: chame quando a tela aparecer.
	Opened func()
	Close  func()

	part     cp.SharePart
	port     int // a do preview
	cancel   context.CancelCauseFunc
	person   cp.User
	signedIn func(context.Context) error
	timer    *time.Timer
	checked  time.Time
	// telling protege o aviso da gravação, um por vez. say o leva à pessoa, nil até a tela dela
	// estar pronta; told é o último que ela recebeu, e understands, se a página dela o mostra.
	// Ver recording.go.
	telling           sync.Mutex
	say               func(on bool) error
	told, understands bool
	// doubt diz que a última conferência não teve resposta: o que está aberto espera, e nada
	// novo entra por esta conexão.
	doubt bool
}

// watchers são as conexões abertas. O valor zero está pronto para uso.
type watchers struct {
	mu   sync.Mutex
	open []*Watch
}

func (w *watchers) add(n *Watch) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	people, windows, reads := map[string]bool{}, 0, 0
	for _, o := range w.open {
		if o.part != "" {
			if o.person.ID == n.person.ID && o.part != cp.SharePreview {
				reads++
			}
			continue
		}
		if o.SandboxID != n.SandboxID || o.Session != n.Session {
			continue
		}
		if o.person.ID == n.person.ID {
			windows++
		} else {
			people[o.person.ID] = true
		}
	}
	switch {
	case n.part == cp.SharePreview: // uma por login: ver visits
	case n.part != "":
		if reads >= maxReads {
			return TooManyReads
		}
	case windows >= maxWindows:
		return TooManyWindows
	case len(people) >= maxWatching:
		return Full
	}
	w.open = append(w.open, n)
	return nil
}

func (w *watchers) remove(n *Watch) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.open = slices.DeleteFunc(w.open, func(o *Watch) bool { return o == n })
	n.timer.Stop()
}

// sure diz se a conexão continua aberta, e a última conferência dela teve resposta.
func (w *watchers) sure(o *Watch) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return o.Err() == nil && !o.doubt
}

func (w *watchers) list() []*Watch {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.open)
}

func (w *watchers) has(shareID string) bool {
	return slices.ContainsFunc(w.list(), func(o *Watch) bool { return o.ID == shareID && o.part == "" })
}

// cut derruba as conexões de um convite.
func (w *watchers) cut(shareID string, why Reason) {
	for _, o := range w.list() {
		if o.ID == shareID {
			o.cancel(why)
		}
	}
}

// cutPart derruba só quem usa uma parte; com port, menos quem está no preview dela.
func (w *watchers) cutPart(shareID string, p cp.SharePart, port int, why Reason) {
	for _, o := range w.list() {
		if o.ID == shareID && o.part == p && (port == 0 || o.port != port) {
			o.cancel(why)
		}
	}
}

// extend troca o prazo das conexões de um convite.
func (w *watchers) extend(shareID string, until, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, o := range w.open {
		if o.ID == shareID {
			o.timer.Reset(until.Sub(now))
		}
	}
}

// Open começa a acompanhar uma sessão. signedIn diz se o login do navegador ainda
// vale. Quem chama usa o contexto devolvido na conexão toda, e chama Close no fim.
// Um erro do tipo Reason diz a quem foi convidado por que não abriu agora.
func (s *Service) Open(ctx context.Context, user cp.User, shareID string, signedIn func(context.Context) error) (*Watch, error) {
	got, err := s.usable(ctx, user, shareID)
	if err != nil {
		return nil, err
	}
	w, err := s.connect(ctx, got, "", signedIn)
	if err != nil {
		return nil, err
	}
	// Quem revogou entre a conferência e o registro não achou esta conexão.
	if _, err := s.usable(ctx, user, shareID); err != nil {
		s.watching.remove(w)
		w.cancel(err)
		return nil, err
	}
	detail := "sessão=" + w.Session + " dono=" + got.owner.Email
	var opened, closed sync.Once
	var since time.Time // zero até a tela aparecer
	w.Opened = func() {
		opened.Do(func() {
			since = s.now()
			s.audit.Audit(ctx, user, "session.watch_open", w.SandboxID, detail)
		})
	}
	w.Close = func() {
		closed.Do(func() {
			s.watching.remove(w)
			w.cancel(context.Canceled)
			if since.IsZero() {
				return
			}
			why := "saiu"
			if r, ok := errors.AsType[Reason](context.Cause(w)); ok {
				why = r.code()
			}
			ctx, done := s.settle(ctx)
			defer done()
			s.audit.Audit(ctx, user, "session.watch_close", w.SandboxID,
				fmt.Sprintf("%s duração=%s motivo=%s", detail, s.now().Sub(since).Round(time.Second), why))
		})
	}
	return w, nil
}

// connect registra uma conexão de quem usa o convite, que acaba com o prazo dele.
func (s *Service) connect(ctx context.Context, got access, part cp.SharePart, signedIn func(context.Context) error) (*Watch, error) {
	now := s.now()
	w := &Watch{Received: got.received(), SandboxID: got.sandbox.ID, person: got.guest, part: part, signedIn: signedIn, checked: now}
	w.Context, w.cancel = context.WithCancelCause(ctx)
	if part == cp.SharePreview {
		w.port = got.share.PreviewPort
	}
	w.Close = func() {
		s.watching.remove(w)
		w.cancel(context.Canceled)
	}
	w.timer = time.AfterFunc(got.until.Sub(now), func() { w.cancel(Expired) })
	if err := s.watching.add(w); err != nil {
		w.timer.Stop()
		w.cancel(err)
		return nil, err
	}
	return w, nil
}

// usable acha o convite e confere que a pessoa pode usá-lo agora, com a sessão aberta.
func (s *Service) usable(ctx context.Context, user cp.User, shareID string) (access, error) {
	got, err := s.invited(ctx, user, shareID)
	if err == nil && !got.confirmed {
		return access{}, Unavailable
	}
	return got, err
}

// invited acha o convite e confere que ele é da pessoa e ainda vale. Para qualquer
// outra, ele não existe.
func (s *Service) invited(ctx context.Context, user cp.User, shareID string) (access, error) {
	shares, err := s.store.SessionShares(ctx, cp.ShareFilter{ID: shareID, UserID: user.ID})
	if err != nil {
		return access{}, err
	}
	if shareID == "" || user.ID == "" || len(shares) != 1 {
		return access{}, cp.ErrNotFound
	}
	if err := cp.Authorize(user, cp.WatchSession, shares[0].Resource()); err != nil {
		return access{}, err
	}
	got, err := s.check(ctx, s.look(), shares[0])
	if _, refused := errors.AsType[Reason](err); refused {
		return access{}, cp.ErrNotFound
	}
	return got, err
}

// Refresh confere todos os convites, todas as conexões e todas as ofertas: encerra o
// que deixou de valer. Quem muda acesso, times ou política o chama; Run, de tempos em
// tempos.
func (s *Service) Refresh(ctx context.Context) error {
	look := s.look()
	return errors.Join(s.refreshShares(ctx, look), s.refreshHandoffs(ctx, look, cp.HandoffFilter{}))
}

func (s *Service) refreshShares(ctx context.Context, look *lookup) error {
	open, driving := s.watching.list(), s.driving.ids()
	drives, err := s.store.SessionDrives(ctx, cp.DriveFilter{}) // antes dos convites; ver refreshDrives
	if err != nil {
		s.unconfirmed(open)
		return err
	}
	shares, err := s.store.SessionShares(ctx, cp.ShareFilter{})
	if err != nil {
		s.unconfirmed(open)
		return err
	}
	valid, failed := map[string]access{}, s.sweepSuggestions(ctx)
	suggestions, err := s.store.Suggestions(ctx, cp.SuggestionFilter{})
	if err != nil {
		failed = err
	}
	unknown := map[string]bool{}
	for _, o := range shares {
		got, err := s.check(ctx, look, o)
		why, refused := errors.AsType[Reason](err)
		switch {
		case refused:
			if _, err := s.end(ctx, cp.Platform, "session.share_end", cp.ShareFilter{ID: o.ID}, why); err != nil {
				failed = err
			}
			// Sem apagar o convite, quem estava vendo sai do mesmo jeito.
			s.watching.cut(o.ID, why)
		case err != nil:
			failed, unknown[o.ID] = err, true
		default:
			valid[o.ID] = got
			if err := s.dropParts(ctx, got); err != nil {
				failed = err
			}
			if err := s.dropSuggestions(ctx, got, suggestions); err != nil {
				failed = err
			}
		}
	}
	s.dropOrphans(driving, drives)
	if err := s.refreshDrives(ctx, drives, valid, unknown); err != nil {
		failed = err
	}
	for _, w := range open {
		got, ok := valid[w.ID]
		switch {
		case unknown[w.ID]:
			s.unconfirmed([]*Watch{w})
			continue
		case !ok: // o convite não existe mais; se já foi cortada, a causa é a primeira
			w.cancel(Lost)
			continue
		case w.part != "" && !got.opens(w.part), w.port != got.port() && w.part == cp.SharePreview:
			w.cancel(PartOff)
			continue
		}
		switch err := w.signedIn(ctx); {
		case errors.Is(err, cp.ErrLoginEnded):
			w.cancel(SignedOut)
		case err != nil:
			failed = err
			s.unconfirmed([]*Watch{w})
		default:
			s.watching.confirm(w, got.until, s.now())
		}
	}
	return failed
}

func (w *watchers) confirm(o *Watch, until, now time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	o.checked, o.doubt = now, false
	if slices.Contains(w.open, o) {
		o.timer.Reset(until.Sub(now))
	}
}

// unconfirmed fecha as conexões que ficaram tempo demais sem confirmação.
func (s *Service) unconfirmed(open []*Watch) {
	for _, w := range open {
		s.watching.mu.Lock()
		w.doubt = true
		late := s.now().Sub(w.checked) > grace
		s.watching.mu.Unlock()
		if late {
			w.cancel(Unavailable)
		}
	}
}

// Recheck é o Refresh de quem acabou de mudar um acesso. Uma falha não desfaz a
// mudança: Run confere de novo em seguida. Um banco que não responde conta como
// falha: presa a ele, a conferência não fecharia quem ficou sem confirmação.
func (s *Service) Recheck(ctx context.Context) {
	ctx, done := s.settle(ctx)
	defer done()
	if err := s.Refresh(ctx); err != nil {
		s.log.WarnContext(ctx, "não foi possível conferir quem acompanha as sessões", "erro", err)
	}
}

// Run confere os convites até ctx acabar.
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.Recheck(ctx)
		}
	}
}
