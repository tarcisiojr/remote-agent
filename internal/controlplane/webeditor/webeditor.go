// Package webeditor abre o workspace de uma sandbox num editor de código no navegador, sem
// terminal (ADR 0068).
//
// O editor roda num ambiente à parte, ao lado do da sandbox: tem o workspace dela e nenhum
// login, segredo ou credencial da conta de código. Ele não publica porta. O agentd de dentro
// dele liga para o Relay com um token próprio, e a pessoa chega por um endereço só daquele
// editor, atendido pelo proxy de preview, que confere cada pedido em Check. O git dele passa
// pela plataforma, que confere cada pedido em Git.
//
// Há no máximo um por sandbox. O que se sabe dele fica na memória deste processo: um reinício
// encerra os editores, e Sweep apaga o ambiente que tiver sobrado.
package webeditor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/preview"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

const (
	// IdleAfter é quanto o editor espera sem ninguém nele.
	IdleAfter = 15 * time.Minute

	checkEvery   = 30 * time.Second
	checkTimeout = 10 * time.Second
	// checkPatience é quanto um editor aberto espera por uma conferência sem resposta.
	checkPatience = time.Minute
	// minWait é o piso entre duas conferências que ninguém pediu.
	minWait = time.Second
	// startTimeout cobre baixar a imagem na primeira vez.
	startTimeout = 5 * time.Minute
	readyEvery   = 500 * time.Millisecond
	stopTimeout  = time.Minute
	sweepEvery   = time.Minute
	// rememberEnded é por quanto tempo o endereço de um editor encerrado diz o motivo.
	rememberEnded = time.Hour
	// rememberUse é por quanto tempo o último uso conta para a sandbox não ser suspensa: o
	// maior prazo de inatividade que um administrador pode escolher.
	rememberUse = 30 * 24 * time.Hour
	// tokenSlack é quanto o token do Relay dura além do prazo.
	tokenSlack = 10 * time.Minute
)

// Platform é o que se usa do serviço de sandboxes.
type Platform interface {
	Get(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Sandbox, error)
	PolicyFor(ctx context.Context, teamID string) (cp.Policy, error)
	CheckWebEditor(ctx context.Context, userID, sandboxID string) (cp.WebEditorTerms, error)
	WebEditorSpec(ctx context.Context, userID, sandboxID, id string) (provider.WebEditorSpec, error)
	WebEditorMissing() string
	ReserveWebEditor(ctx context.Context, sandboxID string, cpus, memoryMB int) error
	Audit(ctx context.Context, user cp.User, action, target, detail string)
}

// Relay alcança o editor e corta o acesso dele.
type Relay interface {
	DialPort(ctx context.Context, id string, port int) (net.Conn, error)
	Revoke(ctx context.Context, id string, before time.Time) error
}

// Deps é o que o serviço usa.
type Deps struct {
	Platform Platform
	Runner   provider.WebEditorRunner
	Relay    Relay
	Keys     agenttoken.Keys
	// Login confere que o login ainda vale (cp.ErrLoginEnded).
	Login func(ctx context.Context, userID, loginID string) error
	// Changed avisa que um editor acabou: o proxy corta na hora as conexões com ele.
	Changed func()
	Log     *slog.Logger
	Now     func() time.Time
	After   func(time.Duration) <-chan time.Time
}

// Service guarda os editores abertos.
type Service struct {
	Deps

	mu sync.Mutex
	// open são os editores que existem, por sandbox, também os que ainda estão saindo.
	open  map[string]*instance
	ended map[string]ending // por sandbox
	// used é o último uso do editor que acabou, por sandbox. De antes de since, nada se sabe.
	used  map[string]time.Time
	since time.Time
	// owed são as sandboxes cuja reserva não pôde ser devolvida ao fim do editor.
	owed map[string]bool
	// wake se fecha quando tudo precisa ser conferido de novo, e outro toma o lugar dele.
	wake    chan struct{}
	closed  bool
	running sync.WaitGroup

	// reserving ordena as mudanças de reserva: a faxina não zera a de um editor que abre agora.
	reserving sync.Mutex
}

// instance é um editor. O que muda é de Service.mu.
type instance struct {
	id, sandbox, team string
	user              cp.User

	ready       bool
	started     time.Time
	until, seen time.Time

	// over se fecha no fim; why se escreve antes. gone se fecha com o ambiente já apagado, e
	// left é o erro de quem não conseguiu apagá-lo.
	over chan struct{}
	why  string
	gone chan struct{}
	left error
}

// ending é o que se lembra de um editor que acabou.
type ending struct {
	id, user, why string
	at            time.Time
}

// Status é em que pé está um editor.
type Status string

const (
	Starting Status = "starting"
	Ready    Status = "ready"
	Ended    Status = "ended"
)

// Editor é um editor, para a interface.
type Editor struct {
	ID     string `json:"id"`
	Status Status `json:"status"`
	// URL é a página da plataforma que leva ao editor pronto.
	URL       string     `json:"url,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// Reason é por que ele acabou.
	Reason string `json:"reason,omitempty"`
}

// State é o que a página da sessão mostra.
type State struct {
	// Allowed, Seconds e MemoryMB são as regras.
	Allowed  cp.Toggle  `json:"allowed"`
	Seconds  cp.Setting `json:"seconds"`
	MemoryMB cp.Setting `json:"memoryMb"`
	// IdleSeconds é quanto ele espera sem ninguém.
	IdleSeconds int64 `json:"idleSeconds"`
	// Missing é o que falta à instalação para oferecê-lo: "domain" ou "image".
	Missing string  `json:"missing,omitempty"`
	Editor  *Editor `json:"editor,omitempty"`
}

// New cria o serviço.
func New(d Deps) *Service {
	return &Service{
		Deps: d, open: map[string]*instance{}, ended: map[string]ending{}, wake: make(chan struct{}),
		used: map[string]time.Time{}, since: d.Now(), owed: map[string]bool{},
	}
}

// State diz se a sandbox pode ter um editor e o que há com o dela.
func (s *Service) State(ctx context.Context, user cp.User, sandboxID string) (State, error) {
	sb, err := s.Platform.Get(ctx, user, cp.UseWebEditor, sandboxID)
	if err != nil {
		return State{}, err
	}
	p, err := s.Platform.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return State{}, err
	}
	return State{
		Allowed: p.Sandbox.WebEditor, Seconds: p.Sandbox.WebEditorSeconds, MemoryMB: p.Sandbox.WebEditorMemoryMB,
		IdleSeconds: int64(IdleAfter.Seconds()), Missing: s.Platform.WebEditorMissing(), Editor: s.view(user, sandboxID),
	}, nil
}

func (s *Service) view(user cp.User, sandboxID string) *Editor {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.open[sandboxID]; e != nil && e.user.ID == user.ID {
		if e.why != "" { // o ambiente ainda está saindo
			return &Editor{ID: e.id, Status: Ended, Reason: e.why}
		}
		return e.view()
	}
	if last, ok := s.ended[sandboxID]; ok && last.user == user.ID && s.Now().Sub(last.at) < rememberEnded {
		return &Editor{ID: last.id, Status: Ended, Reason: last.why}
	}
	return nil
}

// view é o editor aberto. Chame com mu.
func (e *instance) view() *Editor {
	out := &Editor{ID: e.id, Status: Starting}
	if e.ready {
		out.Status, out.URL, out.ExpiresAt = Ready, fmt.Sprintf(preview.EditorOpenPath, e.id), new(e.until)
	}
	return out
}

// Open abre o editor da sandbox, ou devolve o que já está aberto. Ele começa em segundo plano:
// State diz quando está pronto, ou por que não ficou.
func (s *Service) Open(ctx context.Context, user cp.User, sandboxID string) (*Editor, error) {
	if _, err := s.Platform.Get(ctx, user, cp.UseWebEditor, sandboxID); err != nil {
		return nil, err
	}
	if _, err := s.Platform.CheckWebEditor(ctx, user.ID, sandboxID); err != nil {
		return nil, err
	}
	e, fresh, err := s.register(ctx, user, sandboxID)
	if err != nil {
		return nil, err
	}
	if !fresh {
		s.mu.Lock()
		defer s.mu.Unlock()
		return e.view(), nil
	}
	// Só agora: quem suspende a sandbox depois disto já encontra o editor e o encerra.
	spec, err := s.Platform.WebEditorSpec(ctx, user.ID, sandboxID, e.id)
	var terms cp.WebEditorTerms
	if err == nil {
		terms, err = s.Platform.CheckWebEditor(ctx, user.ID, sandboxID)
	}
	if err == nil {
		spec.Env["AGENTD_TOKEN"], err = s.Keys.Issue(agenttoken.Editor, e.id, spec.Lasts+tokenSlack, s.Now())
	}
	if err != nil {
		s.mu.Lock()
		delete(s.open, sandboxID)
		s.finish(e, "não abriu")
		s.mu.Unlock()
		close(e.gone)
		s.running.Done()
		return nil, err
	}
	s.mu.Lock()
	e.team, e.until = terms.TeamID, e.started.Add(spec.Lasts)
	view := e.view()
	s.mu.Unlock()
	s.Platform.Audit(ctx, user, "sandbox.web_editor_open", sandboxID, e.id)
	go func() {
		defer s.running.Done()
		s.run(e, spec)
	}()
	return view, nil
}

// register guarda um editor novo, ou devolve o que a sandbox já tem. O que está saindo é
// esperado. Quem recebe um novo deve um running.Done.
func (s *Service) register(ctx context.Context, user cp.User, sandboxID string) (*instance, bool, error) {
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return nil, false, fmt.Errorf("%w: a plataforma está reiniciando; tente de novo em instantes", cp.ErrConflict)
		}
		old := s.open[sandboxID]
		if old == nil {
			now := s.Now()
			e := &instance{id: ids.New(cp.WebEditorPrefix), sandbox: sandboxID, user: user, started: now, seen: now, over: make(chan struct{}), gone: make(chan struct{})}
			s.open[sandboxID] = e
			delete(s.ended, sandboxID)
			s.running.Add(1)
			s.mu.Unlock()
			return e, true, nil
		}
		leaving := old.why != ""
		s.mu.Unlock()
		if !leaving {
			return old, false, nil
		}
		select {
		case <-old.gone:
		case <-ctx.Done():
			return nil, false, ctx.Err()
		}
	}
}

// End encerra o editor da sandbox, a pedido da pessoa.
func (s *Service) End(ctx context.Context, user cp.User, sandboxID string) error {
	if _, err := s.Platform.Get(ctx, user, cp.UseWebEditor, sandboxID); err != nil {
		return err
	}
	return s.Stop(ctx, sandboxID, "você o encerrou")
}

// Stop encerra o editor da sandbox, se há um, e só volta com o ambiente dele apagado.
func (s *Service) Stop(ctx context.Context, sandboxID, why string) error {
	s.mu.Lock()
	e := s.open[sandboxID]
	if e != nil {
		s.finish(e, why)
	}
	s.mu.Unlock()
	if e == nil {
		return nil
	}
	select {
	case <-e.gone:
		return e.left
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Activity diz se a sandbox tem um editor aberto e quando alguém o usou pela última vez.
func (s *Service) Activity(sandboxID string) cp.WebEditorActivity {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.open[sandboxID]; e != nil {
		return cp.WebEditorActivity{Open: e.why == "", SeenAt: e.seen}
	}
	if at, ok := s.used[sandboxID]; ok {
		return cp.WebEditorActivity{SeenAt: at}
	}
	return cp.WebEditorActivity{SeenAt: s.since, Guessed: true}
}

// reserve registra no uso da sandbox o que o editor dela ocupa; zero é sem editor. A falha não
// o impede de abrir, e a de devolver fica para a faxina.
func (s *Service) reserve(ctx context.Context, sandboxID string, cpus, memoryMB int) {
	s.reserving.Lock()
	defer s.reserving.Unlock()
	s.setReserve(ctx, sandboxID, cpus, memoryMB)
}

// setReserve é reserve para quem já tem reserving.
func (s *Service) setReserve(ctx context.Context, sandboxID string, cpus, memoryMB int) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	err := s.Platform.ReserveWebEditor(ctx, sandboxID, cpus, memoryMB)
	if err != nil {
		s.Log.WarnContext(ctx, "recursos do editor não registrados no uso", "sandbox", sandboxID, "erro", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil && memoryMB == 0 {
		s.owed[sandboxID] = true
	} else {
		delete(s.owed, sandboxID)
	}
}

// settle devolve as reservas que ficaram, das sandboxes sem editor.
func (s *Service) settle(ctx context.Context) {
	s.mu.Lock()
	owed := slices.Collect(maps.Keys(s.owed))
	s.mu.Unlock()
	for _, id := range owed {
		s.reserving.Lock()
		s.mu.Lock()
		free := s.open[id] == nil
		s.mu.Unlock()
		if free {
			s.setReserve(ctx, id, 0, 0)
		}
		s.reserving.Unlock()
	}
}

// Check confere um pedido ao editor: o login, a pessoa, a regra e a sandbox. O proxy a chama no
// começo de cada conexão e de tempos em tempos enquanto ela dura, e é assim que se sabe que há
// alguém no editor.
func (s *Service) Check(ctx context.Context, userID, loginID, id string) error {
	if err := s.Login(ctx, userID, loginID); err != nil {
		return err
	}
	e, err := s.find(userID, id)
	if err != nil {
		return err
	}
	if err := s.confirm(ctx, e); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e.seen = s.Now()
	return nil
}

// confirm confere que o editor está pronto e ainda pode existir.
func (s *Service) confirm(ctx context.Context, e *instance) error {
	terms, err := s.Platform.CheckWebEditor(ctx, e.user.ID, e.sandbox)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case e.why != "":
		return &cp.WebEditorEndedError{Why: e.why}
	case terms.TeamID != e.team:
		return cp.ErrNotFound
	case !e.ready:
		return fmt.Errorf("%w: o editor ainda está iniciando", cp.ErrConflict)
	}
	return nil
}

// Git é o que o git de um editor alcança: o da sandbox dele.
type Git struct {
	SandboxID string
	OpenedBy  cp.User
	// Over se fecha com o fim do editor: o que estava em andamento para.
	Over <-chan struct{}
}

// Git confere um pedido de git do editor id, que o Relay já autenticou. Não conta como uso: o
// código do projeto também o chama, e manteria o editor aberto sem ninguém.
func (s *Service) Git(ctx context.Context, id string) (Git, error) {
	s.mu.Lock()
	var e *instance
	for _, open := range s.open {
		if open.id == id {
			e = open
		}
	}
	s.mu.Unlock()
	if e == nil {
		return Git{}, &cp.WebEditorEndedError{Why: "ele não está mais aberto"}
	}
	if err := s.confirm(ctx, e); err != nil {
		return Git{}, err
	}
	return Git{SandboxID: e.sandbox, OpenedBy: e.user, Over: e.over}, nil
}

// find acha o editor da pessoa pelo id. O que acabou diz o motivo só a ela.
func (s *Service) find(userID, id string) (*instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.open {
		if e.id != id || e.user.ID != userID {
			continue
		}
		if e.why != "" {
			return nil, &cp.WebEditorEndedError{Why: e.why}
		}
		return e, nil
	}
	for _, last := range s.ended {
		if last.id == id && last.user == userID {
			return nil, &cp.WebEditorEndedError{Why: last.why}
		}
	}
	return nil, cp.ErrNotFound
}

// Recheck faz os editores conferirem agora se ainda podem existir.
func (s *Service) Recheck() {
	s.mu.Lock()
	defer s.mu.Unlock()
	close(s.wake)
	s.wake = make(chan struct{})
}

// Close encerra todos e espera os ambientes saírem. Nenhum outro começa.
func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	for _, e := range s.open {
		s.finish(e, "a plataforma reiniciou")
	}
	s.mu.Unlock()
	s.running.Wait()
}

// finish marca o fim do editor. Vale o primeiro motivo. Chame com mu.
func (s *Service) finish(e *instance, why string) {
	if e.why == "" {
		e.why = why
		close(e.over)
	}
}

// run cuida do editor, do começo ao ambiente apagado.
func (s *Service) run(e *instance, spec provider.WebEditorSpec) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-e.over:
			cancel() // interrompe também o que ainda estava começando
		case <-stop:
		}
	}()

	s.reserve(ctx, e.sandbox, spec.CPUs, spec.MemoryMB)
	// Desde já: a regra que se desliga com ele começando também o encerra na hora.
	var watching sync.WaitGroup
	watching.Go(func() {
		if why := s.watch(ctx, e); why != "" {
			s.mu.Lock()
			s.finish(e, why)
			s.mu.Unlock()
		}
	})
	why := s.start(ctx, spec)
	if why == "" {
		// O que mudou antes de watch escutar. Sem resposta, watch decide.
		why, _ = s.check(ctx, e)
	}
	s.mu.Lock()
	if why != "" {
		s.finish(e, why)
	} else if e.why == "" {
		e.ready = true
		e.seen = s.Now()
	}
	s.mu.Unlock()
	<-e.over
	watching.Wait()
	s.mu.Lock()
	why = e.why
	s.mu.Unlock()
	s.clean(e, why)
}

// clean corta o acesso ao editor e apaga o ambiente dele.
func (s *Service) clean(e *instance, why string) {
	s.Changed()
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	if err := s.Relay.Revoke(ctx, e.id, s.Now()); err != nil {
		s.Log.WarnContext(ctx, "o Relay não registrou o fim do editor; o token dele vale até vencer", "editor", e.id, "erro", err)
	}
	err := s.Runner.StopWebEditor(ctx, e.id)
	if err != nil {
		s.Log.ErrorContext(ctx, "o ambiente do editor não foi apagado; a faxina tenta de novo", "editor", e.id, "sandbox", e.sandbox, "erro", err)
	}
	// Com um contexto novo: o de cima pode ter vencido esperando o ambiente sair.
	after, done := context.WithTimeout(context.Background(), checkTimeout)
	defer done()
	s.reserve(after, e.sandbox, 0, 0)
	s.Platform.Audit(after, e.user, "sandbox.web_editor_end", e.sandbox, why)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	for id, last := range s.ended {
		if now.Sub(last.at) >= rememberEnded {
			delete(s.ended, id)
		}
	}
	maps.DeleteFunc(s.used, func(_ string, at time.Time) bool { return now.Sub(at) >= rememberUse })
	s.used[e.sandbox] = e.seen
	s.ended[e.sandbox] = ending{e.id, e.user.ID, why, now}
	delete(s.open, e.sandbox)
	e.left = err
	close(e.gone)
}

// start cria o ambiente e espera o editor atender; devolve por que não deu.
func (s *Service) start(ctx context.Context, spec provider.WebEditorSpec) string {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	err := s.Runner.StartWebEditor(ctx, spec)
	for err == nil {
		if s.answers(ctx, spec.ID) {
			return ""
		}
		// Sem resposta do provider, tenta de novo até o prazo.
		if gone, _ := s.gone(ctx, spec.ID); gone != "" {
			return gone
		}
		select {
		case <-s.After(readyEvery):
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	if errors.Is(err, provider.ErrNoRoom) {
		return provider.ErrNoRoom.Error()
	}
	if !errors.Is(err, context.Canceled) {
		s.Log.ErrorContext(ctx, "o editor no navegador não iniciou", "editor", spec.ID, "sandbox", spec.SandboxID, "erro", err)
	}
	return "ele não iniciou; tente de novo ou fale com quem administra a plataforma"
}

// answers diz se o editor já atende.
func (s *Service) answers(ctx context.Context, id string) bool {
	client := http.Client{Timeout: checkTimeout, Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return s.Relay.DialPort(ctx, id, protocol.WebEditorPort)
		},
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/healthz", nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// gone diz por que o ambiente do editor parou sozinho; vazio, ele está no ar.
func (s *Service) gone(ctx context.Context, id string) (string, error) {
	list, err := s.Runner.WebEditors(ctx)
	if err != nil {
		return "", err
	}
	for _, e := range list {
		switch {
		case e.ID != id:
		case e.OutOfMemory:
			return "faltou memória", nil
		case e.Running:
			return "", nil
		default:
			return "ele parou sozinho", nil
		}
	}
	return "o ambiente dele foi removido", nil
}

const outOfTime = "o prazo dele acabou"

// watch confere o editor enquanto ele existe, também começando, e devolve por que acabou.
func (s *Service) watch(ctx context.Context, e *instance) string {
	confirmed := s.Now()
	s.mu.Lock()
	wake := s.wake
	s.mu.Unlock()
	for {
		s.mu.Lock()
		wait := max(min(e.until.Sub(s.Now()), checkEvery), minWait)
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return ""
		case <-s.After(wait):
		case <-wake:
			s.mu.Lock()
			wake = s.wake
			s.mu.Unlock()
		}
		s.mu.Lock()
		over := !s.Now().Before(e.until)
		s.mu.Unlock()
		if over {
			return outOfTime // não depende de o banco responder
		}
		why, err := s.check(ctx, e)
		if why != "" {
			return why
		}
		if err == nil {
			confirmed = s.Now()
		} else if s.Now().Sub(confirmed) >= checkPatience {
			s.Log.Warn("editor no navegador encerrado sem conferência", "sandbox", e.sandbox, "erro", err)
			return "não foi possível conferir se ele ainda pode ficar aberto"
		}
	}
}

// check diz por que o editor não pode continuar; o erro é não ter dado para saber.
func (s *Service) check(ctx context.Context, e *instance) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	terms, err := s.Platform.CheckWebEditor(ctx, e.user.ID, e.sandbox)
	if err != nil {
		return refusal(err), err
	}
	s.mu.Lock()
	// Encurtar o prazo vale para os que já existem; aumentar, não.
	if until := e.started.Add(terms.Lasts); until.Before(e.until) {
		e.until = until
	}
	now, until, seen, ready := s.Now(), e.until, e.seen, e.ready
	s.mu.Unlock()
	switch {
	case terms.TeamID != e.team:
		return "a sandbox mudou de time", nil
	case !now.Before(until):
		return outOfTime, nil
	case now.Sub(seen) >= IdleAfter:
		return fmt.Sprintf("ninguém o usava havia %d minutos", int(IdleAfter.Minutes())), nil
	case !ready:
		return "", nil // o ambiente ainda está sendo criado; start cuida dele
	}
	return s.gone(ctx, e.id)
}

// refusal é o que a pessoa lê quando err é um não; vazio, é a falta de resposta.
func refusal(err error) string {
	if off, is := errors.AsType[*cp.WebEditorOffError](err); is {
		return off.Error()
	}
	switch {
	case errors.Is(err, cp.ErrConflict):
		return "a sandbox não está mais ligada"
	case errors.Is(err, cp.ErrNotFound), errors.Is(err, cp.ErrForbidden):
		return "você não tem mais acesso a esta sandbox"
	}
	return ""
}

// Run apaga de tempos em tempos os ambientes sem dono, até ctx acabar.
func (s *Service) Run(ctx context.Context) {
	for {
		if err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
			s.Log.WarnContext(ctx, "a faxina dos editores no navegador falhou", "erro", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.After(sweepEvery):
		}
	}
}

// Sweep apaga os ambientes de editor que nenhum editor aberto usa: os de antes de um reinício e
// os que não saíram da primeira vez. Devolve também as reservas que ficaram.
func (s *Service) Sweep(ctx context.Context) error {
	s.settle(ctx)
	list, err := s.Runner.WebEditors(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, found := range list {
		s.mu.Lock()
		e := s.open[found.SandboxID]
		known := e != nil && e.id == found.ID
		s.mu.Unlock()
		if known {
			continue
		}
		if err := s.Relay.Revoke(ctx, found.ID, s.Now()); err != nil {
			s.Log.WarnContext(ctx, "o Relay não registrou o fim do editor", "editor", found.ID, "erro", err)
		}
		if err := s.Runner.StopWebEditor(ctx, found.ID); err != nil {
			errs = append(errs, fmt.Errorf("editor %s: %w", found.ID, err))
			continue
		}
		s.Log.InfoContext(ctx, "ambiente de editor sem dono apagado", "editor", found.ID, "sandbox", found.SandboxID)
	}
	return errors.Join(errs...)
}
