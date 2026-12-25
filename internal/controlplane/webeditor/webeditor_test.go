package webeditor

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/protocol"
)

var (
	errDown = errors.New("fora do ar")
	ana     = cp.User{ID: "ana"}
	keys    = agenttoken.Keys{Current: []byte(strings.Repeat("k", agenttoken.MinKeySize))}
)

// world é tudo o que o serviço usa: a plataforma, o provider e o Relay.
type world struct {
	mu sync.Mutex

	err        error // a resposta de CheckWebEditor
	specErr    error
	loginErr   error
	lasts      time.Duration
	team       string
	reserved   []int // memória, a cada mudança
	reserveErr error
	checks     int // quantas vezes CheckWebEditor foi chamado
	audit      []string

	running  map[string]provider.WebEditor // por id do editor
	spec     provider.WebEditorSpec
	startErr error
	stopErr  error
	listErr  error
	hold     chan struct{} // segura StartWebEditor
	stopping chan struct{} // segura StopWebEditor

	silent  bool // o editor não responde
	revoked []string
	changed int
}

func (w *world) Get(_ context.Context, user cp.User, action cp.Action, id string) (cp.Sandbox, error) {
	if action != cp.UseWebEditor || user.ID != "ana" {
		return cp.Sandbox{}, cp.ErrNotFound
	}
	return cp.Sandbox{ID: id, OwnerID: "ana", State: cp.StateRunning}, nil
}

func (w *world) PolicyFor(context.Context, string) (cp.Policy, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return cp.Policy{Rules: cp.Rules{Sandbox: cp.EffectiveSandbox(cp.SandboxRules{WebEditor: new(true)}, nil)}}, w.specErr
}

func (w *world) CheckWebEditor(context.Context, string, string) (cp.WebEditorTerms, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.checks++
	return cp.WebEditorTerms{TeamID: w.team, Lasts: w.lasts}, w.err
}

func (w *world) WebEditorSpec(_ context.Context, _, sandboxID, id string) (provider.WebEditorSpec, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return provider.WebEditorSpec{ID: id, SandboxID: sandboxID, Env: map[string]string{}, MemoryMB: 2048, CPUs: 2, Lasts: w.lasts}, w.specErr
}

func (w *world) WebEditorMissing() string { return "" }

func (w *world) ReserveWebEditor(_ context.Context, _ string, _, memoryMB int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.reserveErr == nil {
		w.reserved = append(w.reserved, memoryMB)
	}
	return w.reserveErr
}

func (w *world) Audit(_ context.Context, user cp.User, action, target, detail string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.audit = append(w.audit, strings.Join([]string{user.ID, action, target, detail}, "|"))
}

func (w *world) StartWebEditor(ctx context.Context, spec provider.WebEditorSpec) error {
	w.mu.Lock()
	hold := w.hold
	w.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.startErr != nil {
		return w.startErr
	}
	w.spec = spec
	w.running[spec.ID] = provider.WebEditor{ID: spec.ID, SandboxID: spec.SandboxID, Running: true}
	return nil
}

func (w *world) StopWebEditor(ctx context.Context, id string) error {
	w.mu.Lock()
	wait := w.stopping
	w.mu.Unlock()
	if wait != nil {
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopErr == nil {
		delete(w.running, id)
	}
	return w.stopErr
}

func (w *world) WebEditors(context.Context) ([]provider.WebEditor, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []provider.WebEditor
	for _, e := range w.running {
		out = append(out, e)
	}
	return out, w.listErr
}

func (w *world) DialPort(_ context.Context, id string, port int) (net.Conn, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.silent || !w.running[id].Running || port != protocol.WebEditorPort {
		return nil, errDown
	}
	here, there := net.Pipe()
	go func() {
		defer there.Close()
		req, err := http.ReadRequest(bufio.NewReader(there))
		if err == nil && req.URL.Path == "/healthz" {
			_, _ = io.WriteString(there, "HTTP/1.1 200 OK\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		}
	}()
	return here, nil
}

func (w *world) Revoke(_ context.Context, id string, _ time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.revoked = append(w.revoked, id)
	return errDown // só um aviso no log
}

// set muda o mundo com a trava dele.
func (w *world) set(change func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change()
}

func (w *world) log() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(w.audit, "\n")
}

func (w *world) ids() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for id := range w.running {
		out = append(out, id)
	}
	return out
}

func newService() (*Service, *world) {
	w := &world{lasts: time.Hour, running: map[string]provider.WebEditor{}}
	return New(Deps{
		Platform: w, Runner: w, Relay: w, Keys: keys, Log: cptest.QuietLog(), Now: time.Now, After: time.After,
		Login:   func(context.Context, string, string) error { w.mu.Lock(); defer w.mu.Unlock(); return w.loginErr },
		Changed: func() { w.set(func() { w.changed++ }) },
	}), w
}

// opened abre o editor da sandbox e espera ele ficar pronto.
func opened(t *testing.T, s *Service) *Editor {
	t.Helper()
	if _, err := s.Open(t.Context(), ana, "sbx-1"); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	e := now(t, s)
	if e == nil || e.Status != Ready {
		t.Fatalf("não ficou pronto: %+v", e)
	}
	return e
}

func now(t *testing.T, s *Service) *Editor {
	t.Helper()
	state, err := s.State(t.Context(), ana, "sbx-1")
	if err != nil {
		t.Fatal(err)
	}
	return state.Editor
}

// ends confere que o editor acabou por why e não deixou nada.
func ends(t *testing.T, s *Service, w *world, why string) {
	t.Helper()
	synctest.Wait()
	e := now(t, s)
	if e == nil || e.Status != Ended || e.Reason != why || e.URL != "" {
		t.Fatalf("devia ter acabado por %q: %+v", why, e)
	}
	if !strings.HasSuffix(w.log(), "ana|sandbox.web_editor_end|sbx-1|"+why) {
		t.Errorf("auditoria: %s", w.log())
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.running) != 0 || w.reserved[len(w.reserved)-1] != 0 || !slices.Contains(w.revoked, e.ID) || w.changed == 0 {
		t.Errorf("sobrou algo: ambientes=%v reservado=%v revogados=%v avisos=%d", w.running, w.reserved, w.revoked, w.changed)
	}
}

func TestAbreUmPorSandboxEEncerra(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := newService()
		defer s.Close()
		w.hold = make(chan struct{})
		first, err := s.Open(t.Context(), ana, "sbx-1")
		if err != nil || first.Status != Starting || first.URL != "" {
			t.Fatalf("%+v %v", first, err)
		}
		if err := s.Check(t.Context(), "ana", "lgn-1", first.ID); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("antes de ficar pronto: %v", err)
		}
		again, err := s.Open(t.Context(), ana, "sbx-1")
		if err != nil || again.ID != first.ID {
			t.Errorf("um segundo editor na mesma sandbox: %+v %v", again, err)
		}
		close(w.hold)
		synctest.Wait()
		e := now(t, s)
		if e.Status != Ready || e.URL != "/api/v1/web-editors/"+first.ID+"/open" || !e.ExpiresAt.Equal(time.Now().Add(time.Hour)) {
			t.Fatalf("%+v", e)
		}
		claims, err := keys.Verify(w.spec.Env["AGENTD_TOKEN"], time.Now())
		if err != nil || claims.Kind != agenttoken.Editor || claims.SandboxID != first.ID {
			t.Errorf("o token é só do editor: %+v %v", claims, err)
		}
		if err := s.Check(t.Context(), "ana", "lgn-1", e.ID); err != nil {
			t.Errorf("a dona: %v", err)
		}
		if !s.Activity("sbx-1").Open {
			t.Error("a sandbox tem um editor aberto")
		}
		if err := s.End(t.Context(), ana, "sbx-1"); err != nil {
			t.Fatal(err)
		}
		ends(t, s, w, "você o encerrou")
		if !strings.HasPrefix(w.log(), "ana|sandbox.web_editor_open|sbx-1|"+e.ID) {
			t.Errorf("auditoria: %s", w.log())
		}
		if s.Activity("sbx-1").Open {
			t.Error("não há mais editor")
		}
		if next := opened(t, s); next.ID == e.ID {
			t.Error("o novo editor tem outro endereço")
		}
	})
}

func TestSoADonaUsaOEditor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := newService()
		defer s.Close()
		e := opened(t, s)
		bia := cp.User{ID: "bia"}
		_, stateErr := s.State(t.Context(), bia, "sbx-1")
		_, openErr := s.Open(t.Context(), bia, "sbx-1")
		for what, err := range map[string]error{
			"ver": stateErr, "abrir": openErr, "encerrar": s.End(t.Context(), bia, "sbx-1"),
			"usar": s.Check(t.Context(), "bia", "lgn-2", e.ID), "outro editor": s.Check(t.Context(), "ana", "lgn-1", "wed-outro"),
		} {
			if !errors.Is(err, cp.ErrNotFound) {
				t.Errorf("%s: %v", what, err)
			}
		}
		w.set(func() { w.loginErr = cp.ErrLoginEnded })
		if err := s.Check(t.Context(), "ana", "lgn-1", e.ID); !errors.Is(err, cp.ErrLoginEnded) {
			t.Errorf("o login acabou: %v", err)
		}
		w.set(func() { w.loginErr = nil })
		if err := s.End(t.Context(), ana, "sbx-1"); err != nil {
			t.Fatal(err)
		}
		// Só ela lê por que ele acabou.
		if err := s.Check(t.Context(), "ana", "lgn-1", e.ID); !errors.As(err, new(*cp.WebEditorEndedError)) || !strings.Contains(err.Error(), "você o encerrou") {
			t.Errorf("a dona: %v", err)
		}
		if err := s.Check(t.Context(), "bia", "lgn-2", e.ID); errors.As(err, new(*cp.WebEditorEndedError)) || !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("outra pessoa: %v", err)
		}
	})
}

// O git vale com o editor pronto e só com ele: não conta como uso, e o fim o interrompe.
func TestGitSoComOEditorAberto(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := newService()
		defer s.Close()
		w.hold = make(chan struct{})
		starting, err := s.Open(t.Context(), ana, "sbx-1")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Git(t.Context(), starting.ID); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("ainda iniciando: %v", err)
		}
		close(w.hold)
		synctest.Wait()
		seen := s.Activity("sbx-1").SeenAt
		time.Sleep(time.Minute)
		git, err := s.Git(t.Context(), starting.ID)
		if err != nil || git.SandboxID != "sbx-1" || git.OpenedBy.ID != "ana" {
			t.Fatalf("%+v %v", git, err)
		}
		if at := s.Activity("sbx-1").SeenAt; !at.Equal(seen) {
			t.Errorf("o git contou como uso: %v e %v", seen, at)
		}
		if _, err := s.Git(t.Context(), "wed-outro"); !errors.As(err, new(*cp.WebEditorEndedError)) {
			t.Errorf("um que não existe: %v", err)
		}
		for name, change := range map[string]func(){
			"a regra desligada": func() { w.err = &cp.WebEditorOffError{Origin: cp.FromTeam} },
			"sem resposta":      func() { w.err = errDown },
			"outro time":        func() { w.team = "web" },
		} {
			w.set(change)
			if _, err := s.Git(t.Context(), starting.ID); err == nil {
				t.Errorf("%s: devia recusar", name)
			}
			w.set(func() { w.err, w.team = nil, "" })
		}
		select {
		case <-git.Over:
			t.Error("acabou antes da hora")
		default:
		}
		w.set(func() { w.stopping = make(chan struct{}) }) // o ambiente demora a sair
		done := make(chan error, 1)
		go func() { done <- s.End(t.Context(), ana, "sbx-1") }()
		synctest.Wait()
		<-git.Over
		if _, err := s.Git(t.Context(), starting.ID); !errors.As(err, new(*cp.WebEditorEndedError)) {
			t.Errorf("saindo, já não vale: %v", err)
		}
		close(w.stopping)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if _, err := s.Git(t.Context(), starting.ID); !errors.As(err, new(*cp.WebEditorEndedError)) {
			t.Errorf("encerrado: %v", err)
		}
	})
}

func TestOQueDeixaDeValerEncerraNaHora(t *testing.T) {
	for name, c := range map[string]struct {
		change func(w *world)
		why    string
	}{
		"a regra desligou":     {func(w *world) { w.err = &cp.WebEditorOffError{Origin: cp.FromTeam} }, "o time não deixa abrir o editor no navegador"},
		"a sandbox parou":      {func(w *world) { w.err = cp.ErrConflict }, "a sandbox não está mais ligada"},
		"perdeu o acesso":      {func(w *world) { w.err = cp.ErrNotFound }, "você não tem mais acesso a esta sandbox"},
		"mudou de time":        {func(w *world) { w.team = "web" }, "a sandbox mudou de time"},
		"encurtou o prazo":     {func(w *world) { w.lasts = time.Nanosecond }, "o prazo dele acabou"},
		"faltou memória":       {func(w *world) { w.stopped(provider.WebEditor{OutOfMemory: true}) }, "faltou memória"},
		"parou sozinho":        {func(w *world) { w.stopped(provider.WebEditor{}) }, "ele parou sozinho"},
		"removido por fora":    {func(w *world) { clear(w.running) }, "o ambiente dele foi removido"},
		"prazo maior não vale": {func(w *world) { w.lasts = 5 * time.Hour }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, w := newService()
				defer s.Close()
				e := opened(t, s)
				time.Sleep(time.Second)
				w.set(func() { c.change(w) })
				s.Recheck()
				if c.why != "" {
					ends(t, s, w, c.why)
					return
				}
				synctest.Wait()
				if still := now(t, s); still.Status != Ready || !still.ExpiresAt.Equal(*e.ExpiresAt) {
					t.Errorf("%+v, antes %+v", still, e)
				}
			})
		})
	}
}

func (w *world) stopped(as provider.WebEditor) {
	for id, e := range w.running {
		as.ID, as.SandboxID = e.ID, e.SandboxID
		w.running[id] = as
	}
}

func TestAcabaPorFaltaDeUsoENoPrazo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := newService()
		defer s.Close()
		e := opened(t, s)
		for range 20 { // com alguém nele, a conferência chega a cada meio minuto
			time.Sleep(checkEvery)
			if err := s.Check(t.Context(), "ana", "lgn-1", e.ID); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(IdleAfter - time.Minute)
		if still := now(t, s); still.Status != Ready {
			t.Fatalf("ainda no prazo da falta de uso: %+v", still)
		}
		time.Sleep(2 * time.Minute)
		ends(t, s, w, "ninguém o usava havia 15 minutos")

		e = opened(t, s)
		for now(t, s).Status == Ready {
			time.Sleep(checkEvery)
			_ = s.Check(t.Context(), "ana", "lgn-1", e.ID)
		}
		ends(t, s, w, "o prazo dele acabou")
		if late := time.Since(*e.ExpiresAt); late < 0 || late > checkEvery {
			t.Errorf("acabou %s depois do prazo", late)
		}
		time.Sleep(rememberEnded)
		if old := now(t, s); old != nil {
			t.Errorf("o motivo não fica para sempre: %+v", old)
		}
	})
}

func TestSemRespostaEsperaUmPouco(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := newService()
		defer s.Close()
		opened(t, s)
		w.set(func() { w.err = errDown })
		time.Sleep(checkEvery + time.Second)
		w.set(func() { w.err = nil })
		time.Sleep(2 * checkEvery)
		if still := now(t, s); still.Status != Ready {
			t.Fatalf("uma falha passageira não encerra: %+v", still)
		}
		w.set(func() { w.listErr = errDown })
		time.Sleep(checkPatience + 2*checkEvery)
		ends(t, s, w, "não foi possível conferir se ele ainda pode ficar aberto")
	})
}

func TestNaoInicia(t *testing.T) {
	const broken = "ele não iniciou; tente de novo ou fale com quem administra a plataforma"
	for name, c := range map[string]struct {
		change func(w *world)
		why    string
	}{
		"sem espaço":      {func(w *world) { w.startErr = provider.ErrNoRoom }, provider.ErrNoRoom.Error()},
		"o provider cai":  {func(w *world) { w.startErr = errDown }, broken},
		"nunca responde":  {func(w *world) { w.silent = true }, broken},
		"morre no começo": {func(w *world) { w.silent, w.hold = true, make(chan struct{}) }, "faltou memória"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, w := newService()
				defer s.Close()
				c.change(w)
				if _, err := s.Open(t.Context(), ana, "sbx-1"); err != nil {
					t.Fatal(err)
				}
				if w.hold != nil {
					close(w.hold)
					synctest.Wait()
					w.set(func() { w.stopped(provider.WebEditor{OutOfMemory: true}) })
				}
				time.Sleep(startTimeout + time.Second)
				ends(t, s, w, c.why)
			})
		})
	}
}

func TestRecusaNaoCriaNada(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := newService()
		off := &cp.WebEditorOffError{Origin: cp.FromOrganization}
		w.err = off
		if _, err := s.Open(t.Context(), ana, "sbx-1"); !errors.Is(err, off) {
			t.Errorf("a regra: %v", err)
		}
		w.err, w.specErr = nil, errDown
		if _, err := s.Open(t.Context(), ana, "sbx-1"); !errors.Is(err, errDown) {
			t.Errorf("a preparação: %v", err)
		}
		if _, err := s.State(t.Context(), ana, "sbx-1"); !errors.Is(err, errDown) {
			t.Errorf("sem as regras: %v", err)
		}
		w.specErr = nil
		if e := now(t, s); e != nil || w.log() != "" || len(w.reserved) != 0 {
			t.Errorf("ficou algo: %+v %q %v", e, w.log(), w.reserved)
		}
		s.Close()
		if _, err := s.Open(t.Context(), ana, "sbx-1"); !errors.Is(err, cp.ErrConflict) {
			t.Errorf("reiniciando: %v", err)
		}
	})
}

// Quem suspende ou apaga a sandbox espera o editor sair, também o que ainda começava.
func TestPararEsperaOAmbienteSair(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := newService()
		defer s.Close()
		if err := s.Stop(t.Context(), "sbx-1", "x"); err != nil {
			t.Errorf("sem editor: %v", err)
		}
		w.hold = make(chan struct{})
		if _, err := s.Open(t.Context(), ana, "sbx-1"); err != nil {
			t.Fatal(err)
		}
		if err := s.Stop(t.Context(), "sbx-1", "a sandbox foi suspensa"); err != nil {
			t.Fatal(err)
		}
		ends(t, s, w, "a sandbox foi suspensa")
		w.hold = nil

		e := opened(t, s)
		w.set(func() { w.stopping = make(chan struct{}) })
		short, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := s.Stop(short, "sbx-1", "a sandbox foi suspensa"); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("volta antes de ele sair: %v", err)
		}
		if err := s.Check(t.Context(), "ana", "lgn-1", e.ID); !errors.As(err, new(*cp.WebEditorEndedError)) {
			t.Errorf("saindo, ninguém mais entra: %v", err)
		}
		if _, err := s.Open(short, ana, "sbx-1"); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("o novo espera o anterior: %v", err)
		}
		close(w.stopping)
		if next := opened(t, s); next.ID == e.ID {
			t.Error("é o mesmo editor")
		}
	})
}

func TestFaxinaApagaSoOQueNinguemUsa(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := newService()
		mine := opened(t, s)
		w.set(func() {
			w.running["wed-antigo"] = provider.WebEditor{ID: "wed-antigo", SandboxID: "sbx-1", Running: true}
			w.running["wed-orfao"] = provider.WebEditor{ID: "wed-orfao", SandboxID: "sbx-9"}
		})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { s.Run(ctx); close(done) }()
		synctest.Wait()
		if left := w.ids(); !slices.Equal(left, []string{mine.ID}) {
			t.Errorf("sobraram %v", left)
		}
		// O que não quis sair é tentado de novo.
		w.set(func() { w.stopErr = errDown })
		if err := s.Stop(t.Context(), "sbx-1", "a sandbox foi apagada"); !errors.Is(err, errDown) {
			t.Errorf("quem apaga a sandbox precisa saber: %v", err)
		}
		if err := s.Sweep(t.Context()); !errors.Is(err, errDown) {
			t.Errorf("a faxina: %v", err)
		}
		w.set(func() { w.stopErr = nil })
		time.Sleep(sweepEvery + time.Second)
		if left := w.ids(); len(left) != 0 {
			t.Errorf("sobraram %v", left)
		}
		w.set(func() { w.listErr = errDown })
		time.Sleep(sweepEvery)
		cancel()
		<-done
		s.Close()
	})
}

func TestFecharEncerraTodos(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := newService()
		opened(t, s)
		s.Close()
		ends(t, s, w, "a plataforma reiniciou")
	})
}

// Quem só mexeu no editor e o fechou não pode ver a sandbox ser suspensa em seguida.
func TestOUsoContaDepoisDoFim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		began := time.Now()
		s, _ := newService()
		defer s.Close()
		time.Sleep(time.Hour)
		if got := s.Activity("sbx-1"); got != (cp.WebEditorActivity{SeenAt: began, Guessed: true}) {
			t.Errorf("de antes de a plataforma subir, nada se sabe: %+v", got)
		}
		e := opened(t, s)
		time.Sleep(10 * time.Minute)
		if err := s.Check(t.Context(), "ana", "lgn-1", e.ID); err != nil {
			t.Fatal(err)
		}
		last := time.Now()
		if got := s.Activity("sbx-1"); got != (cp.WebEditorActivity{Open: true, SeenAt: last}) {
			t.Errorf("aberto: %+v", got)
		}
		time.Sleep(time.Minute)
		if err := s.End(t.Context(), ana, "sbx-1"); err != nil {
			t.Fatal(err)
		}
		if got := s.Activity("sbx-1"); got != (cp.WebEditorActivity{SeenAt: last}) {
			t.Errorf("encerrado: %+v", got)
		}
		time.Sleep(rememberUse)
		if _, err := s.Open(t.Context(), ana, "sbx-2"); err != nil {
			t.Fatal(err)
		}
		if err := s.Stop(t.Context(), "sbx-2", "x"); err != nil || len(s.used) != 1 {
			t.Errorf("os usos antigos ficam para sempre: %v %v", s.used, err)
		}
	})
}

func TestOPrazoNaoEsperaOBanco(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := newService()
		defer s.Close()
		e := opened(t, s)
		for time.Until(*e.ExpiresAt) > checkEvery {
			time.Sleep(checkEvery)
			_ = s.Check(t.Context(), "ana", "lgn-1", e.ID)
		}
		w.set(func() { w.err, w.listErr, w.checks = errDown, errDown, 0 })
		time.Sleep(checkEvery + minWait)
		ends(t, s, w, outOfTime)
		if w.checks > 2 {
			t.Errorf("%d conferências seguidas", w.checks)
		}
	})
}

func TestOQueMudaComEleComecandoOEncerra(t *testing.T) {
	for name, c := range map[string]struct {
		change func(w *world)
		why    string
	}{
		"a regra desligou": {func(w *world) { w.err = &cp.WebEditorOffError{Origin: cp.FromTeam} }, "o time não deixa abrir o editor no navegador"},
		"perdeu o acesso":  {func(w *world) { w.err = cp.ErrNotFound }, "você não tem mais acesso a esta sandbox"},
		"mudou de time":    {func(w *world) { w.team = "web" }, "a sandbox mudou de time"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, w := newService()
				defer s.Close()
				start := func() {
					t.Helper()
					w.set(func() { w.err, w.team, w.hold = nil, "", make(chan struct{}) })
					if _, err := s.Open(t.Context(), ana, "sbx-1"); err != nil {
						t.Fatal(err)
					}
					synctest.Wait()
					w.set(func() { c.change(w) })
				}
				start()
				s.Recheck()
				ends(t, s, w, c.why) // sem esperar o ambiente ficar pronto

				start() // o aviso se perdeu: confere antes de dizer que está pronto
				close(w.hold)
				ends(t, s, w, c.why)
			})
		})
	}
}

func TestAReservaQueNaoFoiDevolvidaFicaParaAFaxina(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w := newService()
		defer s.Close()
		last := func() int { w.mu.Lock(); defer w.mu.Unlock(); return w.reserved[len(w.reserved)-1] }
		stuck := func() {
			t.Helper()
			opened(t, s)
			w.set(func() { w.reserveErr = errDown })
			if err := s.End(t.Context(), ana, "sbx-1"); err != nil {
				t.Fatal(err)
			}
			_ = s.Sweep(t.Context()) // o banco segue fora
			w.set(func() { w.reserveErr = nil })
			if last() != 2048 {
				t.Fatalf("reservado: %v", w.reserved)
			}
		}
		stuck()
		if err := s.Sweep(t.Context()); err != nil || last() != 0 {
			t.Errorf("a faxina devia devolver: %v %v", w.reserved, err)
		}

		stuck()
		w.set(func() { w.reserveErr = errDown }) // nem o novo consegue registrar
		opened(t, s)
		w.set(func() { w.reserveErr = nil })
		before := len(w.reserved)
		if err := s.Sweep(t.Context()); err != nil || len(w.reserved) != before {
			t.Errorf("há um editor aberto: %v %v", w.reserved, err)
		}
	})
}
