package blueprints_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/relayclient"
	"remote-agents/internal/controlplane/storetest"
	"remote-agents/internal/protocol"
)

const (
	upkeepRepo = "https://gitlab.example.com/acme/api"
	commit     = "0123456789abcdef0123456789abcdef01234567"
	onlyFiles  = `{"name": "Com teste", "customizations": {"remote-agents": {"checks": ["npm test"]}}}`
)

// upkeepEnv é uma instalação que constrói imagens, com um Relay e um canal de avisos
// comandados pelo teste, e um blueprint da Ana com o teste ligado.
type upkeepEnv struct {
	cptest.Env
	db    *storetest.Faulty
	meter *runMeter
	id    string

	mu     sync.Mutex
	result protocol.Trial
	err    error
	told   []string
	clock  time.Duration
}

func (e *upkeepEnv) Workspace(_ context.Context, _, _ string, out any) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err != nil {
		return e.err
	}
	data, _ := json.Marshal(e.result)
	return json.Unmarshal(data, out)
}

func (e *upkeepEnv) Notify(_ context.Context, userID, text string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.told = append(e.told, userID+"|"+text)
	return nil
}

type runMeter struct {
	runs, routines  []string
	waiting, paused int
}

func (m *runMeter) BlueprintUpkeep(waiting, paused int) { m.waiting, m.paused = waiting, paused }

func (m *runMeter) Routine(name string, err error) {
	if err != nil {
		name += " falhou"
	}
	m.routines = append(m.routines, name)
}

func (m *runMeter) BlueprintRun(kind, reason, result string, _ time.Duration) {
	m.runs = append(m.runs, kind+" "+reason+" "+result)
}

func upkeepSetup(t *testing.T, build func(provider.BuildRequest, io.Writer) error) *upkeepEnv {
	t.Helper()
	vault := cptest.Secrets{GitLab: &cptest.Credential{BaseURL: "https://gitlab.example.com", Token: "glpat"}}
	e := &upkeepEnv{Env: cptest.Setup(t, nil, vault), meter: &runMeter{}}
	e.db = storetest.NewFaulty(e.Store)
	if build == nil {
		build = func(provider.BuildRequest, io.Writer) error { return nil }
	}
	e.Builder = &cptest.Builder{Provider: e.Prov, Build: build}
	e.restart(vault)
	d, err := e.Blueprints.Duplicate(t.Context(), e.Ana, "linux-claude")
	if err != nil {
		t.Fatal(err)
	}
	e.id = d.ID
	e.set(t, e.Ana, blueprints.UpkeepRequest{Test: true, RepoURL: upkeepRepo, Branch: "dev"})
	return e
}

// restart troca os serviços, como um reinício: só o banco fica.
func (e *upkeepEnv) restart(vault cp.UserSecrets) {
	e.Build(cp.Config{AgentKeys: agenttoken.Keys{Current: cptest.Key}, SandboxImage: "img:dev", MaxPerUser: 5}, e.db, e.Builder, cptest.LiveAll{Store: e.Store}, vault)
	e.Svc.UseWorkspace(e)
	e.Svc.UseNotifier(e, "")
	e.Blueprints.UseMeter(e.meter)
	e.Blueprints.UseClock(func() time.Time { return time.Now().Add(e.clock) })
}

func (e *upkeepEnv) set(t *testing.T, user cp.User, req blueprints.UpkeepRequest) blueprints.Upkeep {
	t.Helper()
	req.FilesDigest = e.digest(t)
	u, err := e.Blueprints.SetUpkeep(t.Context(), user, e.id, req)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// digest é o resumo dos arquivos em vigor, como a tela os mostra a quem empresta a conta.
func (e *upkeepEnv) digest(t *testing.T) string {
	t.Helper()
	u, err := e.Blueprints.Upkeep(t.Context(), e.Ana, e.id)
	if err != nil {
		t.Fatal(err)
	}
	if u.InForce == nil {
		return ""
	}
	return u.InForce.Digest
}

func (e *upkeepEnv) save(t *testing.T, user cp.User, base int, file, dockerfile string) cp.BlueprintVersion {
	t.Helper()
	v, _, err := e.Blueprints.Update(t.Context(), user, e.id, blueprints.UpdateRequest{Devcontainer: file, Dockerfile: dockerfile, BaseVersion: base, TestRepo: upkeepRepo})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// pass dá n voltas na rotina, esperando o que cada uma começou.
func (e *upkeepEnv) pass(t *testing.T, n int) {
	t.Helper()
	for range n {
		e.Svc.Wait()
		if _, err := e.Blueprints.Round(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	e.Svc.Wait()
}

func (e *upkeepEnv) detail(t *testing.T) blueprints.Detail {
	t.Helper()
	d, err := e.Blueprints.Detail(t.Context(), e.Ana, e.id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (e *upkeepEnv) last(t *testing.T) cp.BlueprintRun {
	t.Helper()
	list, err := e.Blueprints.Runs(t.Context(), e.Ana, e.id)
	if err != nil || len(list) == 0 {
		t.Fatalf("rodadas: %+v %v", list, err)
	}
	run, err := e.Blueprints.Run(t.Context(), e.Ana, e.id, list[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func (e *upkeepEnv) trials(t *testing.T) []cp.Sandbox {
	t.Helper()
	list, err := e.Svc.Trials(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func (e *upkeepEnv) audited(t *testing.T, action string) (out []string) {
	t.Helper()
	list, err := e.Store.PageAudit(t.Context(), cp.PageQuery{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range list {
		if a.Action == action {
			out = append(out, a.Actor+": "+a.Detail)
		}
	}
	return out
}

func (e *upkeepEnv) answer(r protocol.Trial) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r.Done = true
	e.result = r
}

func TestAVersaoSoValeDepoisDoTeste(t *testing.T) {
	e := upkeepSetup(t, nil)
	v := e.save(t, e.Ana, 0, onlyFiles, "")
	if v.Status != cp.VersionTesting || e.detail(t).Version != 0 {
		t.Fatalf("enquanto o teste corre, vale a original: %+v", v)
	}
	_, _, err := e.Blueprints.Update(t.Context(), e.Ana, e.id, blueprints.UpdateRequest{Devcontainer: onlyFiles, BaseVersion: 1})
	var running *blueprints.TrialRunningError
	if !errors.As(err, &running) || running.Version != 1 || !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("salvar durante o teste: %v", err)
	}
	e.pass(t, 2)
	trials := e.trials(t)
	if len(trials) != 1 || trials[0].RepoURL != upkeepRepo || trials[0].Branch != "dev" || e.last(t).State != cp.RunTesting {
		t.Fatalf("a sandbox de teste: %+v %+v", trials, e.last(t))
	}
	if env := e.Prov.Specs[0].Env; env["AGENTD_CHECKS"] != `["npm test"]` {
		t.Fatalf("o teste é o da versão nova: %v", env)
	}
	e.answer(protocol.Trial{Passed: true, Commit: commit, Output: "\x1b[32mok\x1b[0m\n"})
	e.pass(t, 1)
	run, d := e.last(t), e.detail(t)
	if d.Version != 1 || d.Versions[0].Status != cp.VersionReady || run.State != cp.RunDone || run.Commit != commit || run.Log != "ok\n" || run.FinishedAt == nil || run.StartedAt == nil {
		t.Fatalf("passou: versão %d %+v", d.Version, run)
	}
	if e.pass(t, 1); len(e.trials(t)) != 0 {
		t.Fatal("a sandbox de teste precisa sair")
	}
	if len(e.told) != 0 || !slices.Equal(e.meter.runs, []string{"test edit done"}) {
		t.Fatalf("o que deu certo não avisa: %v %v", e.told, e.meter.runs)
	}
}

func TestAVersaoQueFalhaNoTesteNaoVale(t *testing.T) {
	const secret = "https://interno.example.com/?t=1"
	for name, c := range map[string]struct {
		result protocol.Trial
		err    error
		want   string
	}{
		"comando":    {protocol.Trial{Step: protocol.TrialChecks, Command: "npm test", ExitCode: 1, Output: secret}, nil, "`npm test` terminou com o código 1"},
		"prazo":      {protocol.Trial{Step: protocol.TrialChecks, Command: "npm test", TimedOut: true, Output: secret}, nil, "`npm test` passou do prazo dos comandos"},
		"preparação": {protocol.Trial{Step: protocol.TrialPrepare, Error: secret}, nil, "a preparação da sandbox não terminou"},
		"não rodou":  {protocol.Trial{Step: protocol.TrialChecks, Error: secret}, nil, "os comandos do teste não puderam rodar"},
		"antigo":     {protocol.Trial{}, &relayclient.StatusError{Status: 404, Code: protocol.ErrCodeSessionNotFound}, "a imagem da sandbox desta instalação é anterior a este recurso"},
	} {
		t.Run(name, func(t *testing.T) {
			e := upkeepSetup(t, nil)
			e.save(t, e.Ana, 0, onlyFiles, "")
			e.answer(c.result)
			e.err = c.err
			e.pass(t, 4)
			d, run := e.detail(t), e.last(t)
			if d.Version != 0 || d.Versions[0].Status != cp.VersionRejected || run.State != cp.RunFailed || run.Error != c.want {
				t.Fatalf("versão %d (%s): %+v", d.Version, d.Versions[0].Status, run)
			}
			if c.err == nil && !strings.Contains(run.Log, secret) {
				t.Errorf("quem edita lê a saída: %q", run.Log)
			}
			if len(e.told) != 1 || !strings.HasPrefix(e.told[0], e.Ana.ID+"|") || !strings.Contains(e.told[0], "A original continua valendo") || strings.Contains(e.told[0], secret) {
				t.Errorf("aviso: %q", e.told)
			}
			if a := e.audited(t, "blueprint.test_failed"); len(a) != 1 || !strings.HasPrefix(a[0], "Plataforma: versão 1: ") || !strings.HasSuffix(a[0], "com a conta de Ana") || strings.Contains(a[0], secret) {
				t.Errorf("auditoria: %q", a)
			}
			if other, err := e.Blueprints.Run(t.Context(), e.Bia, e.id, run.ID); err != nil || other.Log != "" || other.Error != c.want {
				t.Errorf("quem só vê não lê a saída: %+v %v", other, err)
			}
			// O que falhou se corrige e se salva de novo.
			e.err = nil
			e.answer(protocol.Trial{Passed: true})
			e.save(t, e.Ana, 1, onlyFiles, "")
			if e.pass(t, 4); e.detail(t).Version != 2 {
				t.Error("a correção deveria valer")
			}
		})
	}
}

func TestConstrucaoVerificacaoETeste(t *testing.T) {
	broken := false
	e := upkeepSetup(t, func(provider.BuildRequest, io.Writer) error {
		if broken {
			return errors.New("apt falhou")
		}
		return nil
	})
	e.answer(protocol.Trial{Passed: true})
	if v := e.save(t, e.Ana, 0, withDockerfile, "FROM img:dev"); v.Status != cp.VersionBuilding {
		t.Fatalf("salvar: %+v", v)
	}
	e.Svc.Wait()
	if d := e.detail(t); d.Version != 0 || d.Versions[0].Status != cp.VersionTesting {
		t.Fatalf("construída, ela ainda não vale: %+v", d.Versions[0])
	}
	e.pass(t, 3)
	if d := e.detail(t); d.Version != 1 || d.Image == "img:dev" {
		t.Fatalf("testada, vale: %+v", d.Blueprint)
	}
	broken = true
	e.save(t, e.Ana, 1, withDockerfile, "FROM img:dev\nUSER root")
	e.pass(t, 1)
	if run := e.last(t); run.State != cp.RunFailed || run.Error != "a imagem não foi construída" || !strings.Contains(e.told[0], "A versão 1 continua valendo") {
		t.Fatalf("build que falha: %+v %v", run, e.told)
	}
	if len(e.trials(t)) != 0 && len(e.Prov.Specs) != 1 {
		t.Fatal("sem imagem, não há o que testar")
	}
}

func TestImagemImpedidaETestadaDepoisDaExcecao(t *testing.T) {
	e := upkeepSetup(t, nil)
	org, _ := e.Store.Organization(t.Context())
	org.Policy.Blueprints = cp.BlueprintRules{BlockFrom: new(cp.SeverityCritical)}
	if err := e.Store.SetOrganization(t.Context(), org); err != nil {
		t.Fatal(err)
	}
	flaw := []provider.Vulnerability{{ID: "CVE-2026-1", Package: "openssl", Version: "1", Fixed: "2", Severity: "CRITICAL"}}
	e.Builder.Scan = func(string) ([]provider.Vulnerability, error) { return flaw, nil }
	e.Builder.DBAt = func() (time.Time, error) { return time.Now().Add(-time.Hour), nil }
	e.answer(protocol.Trial{Passed: true})
	if err := e.Images.UpdateDB(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.save(t, e.Ana, 0, withDockerfile, "FROM img:dev")
	e.pass(t, 1)
	if run, d := e.last(t), e.detail(t); d.Versions[0].Status != cp.VersionBlocked || run.State != cp.RunFailed || !strings.Contains(e.told[0], "as regras impediram a imagem da versão 1") {
		t.Fatalf("impedida: %s %+v %v", d.Versions[0].Status, run, e.told)
	}
	// Uma regra mais frouxa a libera, mas ela ainda precisa passar no teste.
	org, _ = e.Store.Organization(t.Context())
	org.Policy.Blueprints = cp.BlueprintRules{BlockFrom: new(cp.SeverityNever)}
	if err := e.Store.SetOrganization(t.Context(), org); err != nil {
		t.Fatal(err)
	}
	if err := e.Images.Settle(t.Context()); err != nil {
		t.Fatal(err)
	}
	if d := e.detail(t); d.Version != 0 || d.Versions[0].Status != cp.VersionTesting {
		t.Fatalf("liberada: %d %s", d.Version, d.Versions[0].Status)
	}
	e.pass(t, 3)
	if d := e.detail(t); d.Version != 1 {
		t.Fatalf("testada: %s %+v", d.Versions[0].Status, e.last(t))
	}
}

func TestCancelarARodada(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	e := upkeepSetup(t, func(provider.BuildRequest, io.Writer) error {
		started <- struct{}{}
		<-finish
		return nil
	})
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.pass(t, 2)
	run := e.last(t)
	if err := e.Blueprints.CancelRun(t.Context(), e.Bia, e.id, run.ID); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("quem só vê não cancela: %v", err)
	}
	if err := e.Blueprints.CancelRun(t.Context(), e.Ana, e.id, run.ID); err != nil {
		t.Fatal(err)
	}
	if e.pass(t, 2); len(e.trials(t)) != 0 || e.detail(t).Versions[0].Status != cp.VersionRejected || e.last(t).State != cp.RunCanceled || len(e.told) != 0 {
		t.Fatalf("cancelada: %+v %v", e.last(t), e.told)
	}
	if err := e.Blueprints.CancelRun(t.Context(), e.Ana, e.id, run.ID); !errors.Is(err, cp.ErrConflict) {
		t.Fatalf("cancelar de novo: %v", err)
	}
	if err := e.Blueprints.CancelRun(t.Context(), e.Ana, e.id, "run-outra"); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("a que não existe: %v", err)
	}

	// No meio da construção, o resultado dela já não vale.
	e.save(t, e.Ana, 1, withDockerfile, "FROM img:dev")
	<-started
	if err := e.Blueprints.CancelRun(t.Context(), e.Ana, e.id, e.last(t).ID); err != nil {
		t.Fatal(err)
	}
	close(finish)
	e.Svc.Wait()
	d := e.detail(t)
	if d.Version != 0 || d.Versions[0].Status != cp.VersionFailed || !strings.Contains(d.Versions[0].Log, "Cancelada") || !slices.ContainsFunc(e.Prov.Calls, func(c string) bool { return strings.HasPrefix(c, "rmi ") }) {
		t.Fatalf("construção cancelada: %+v %v", d.Versions[0], e.Prov.Calls)
	}
}

func TestTestarAgoraAVersaoEmVigor(t *testing.T) {
	e := upkeepSetup(t, nil)
	if _, err := e.Blueprints.StartRun(t.Context(), e.Bia, e.id, blueprints.RunRequest{Kind: cp.RunTest}); !errors.Is(err, cp.ErrNotFound) {
		t.Fatalf("quem só vê: %v", err)
	}
	if _, err := e.Blueprints.StartRun(t.Context(), e.Ana, e.id, blueprints.RunRequest{Kind: "x"}); !errors.Is(err, cp.ErrInvalidInput) {
		t.Fatalf("tipo desconhecido: %v", err)
	}
	start := func() cp.BlueprintRun {
		t.Helper()
		run, err := e.Blueprints.StartRun(t.Context(), e.Ana, e.id, blueprints.RunRequest{Kind: cp.RunTest})
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	start()
	var running *blueprints.TrialRunningError
	if _, err := e.Blueprints.StartRun(t.Context(), e.Ana, e.id, blueprints.RunRequest{Kind: cp.RunTest}); !errors.As(err, &running) {
		t.Fatalf("uma por vez: %v", err)
	}
	e.answer(protocol.Trial{Step: protocol.TrialChecks, Command: "make", ExitCode: 2})
	e.pass(t, 4)
	if run := e.last(t); run.State != cp.RunFailed || e.detail(t).Version != 0 || strings.Contains(e.told[0], "continua valendo") || !strings.Contains(e.told[0], "versão original") {
		t.Fatalf("a que vale continua valendo: %+v %v", run, e.told)
	}
	// Salvar não espera um teste avulso.
	start()
	e.pass(t, 1)
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.answer(protocol.Trial{Passed: true})
	e.pass(t, 5)
	if d := e.detail(t); d.Version != 1 || len(e.trials(t)) != 0 || !slices.Contains(e.meter.runs, "test manual canceled") {
		t.Fatalf("salvar cancela o teste avulso: %d %v", d.Version, e.meter.runs)
	}
	// Voltar à original também.
	start()
	e.pass(t, 1)
	if err := e.Blueprints.Restore(t.Context(), e.Ana, e.id); err != nil {
		t.Fatal(err)
	}
	if e.pass(t, 1); len(e.trials(t)) != 0 || e.last(t).State != cp.RunCanceled {
		t.Fatalf("restaurar: %+v", e.last(t))
	}
}

func TestOTesteEsperaUmaVaga(t *testing.T) {
	e := upkeepSetup(t, nil)
	limits := e.Svc.DefaultLimits()
	limits.RunningPerUser = 1
	if err := e.Svc.SetLimits(t.Context(), e.Admin, &limits); err != nil {
		t.Fatal(err)
	}
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.pass(t, 3)
	if run := e.last(t); run.State != cp.RunWaiting || len(e.trials(t)) != 0 || e.meter.waiting != 1 {
		t.Fatalf("sem vaga, espera: %+v", run)
	}
	e.clock = 25 * time.Hour
	e.pass(t, 1)
	if run := e.last(t); run.State != cp.RunFailed || !strings.Contains(run.Error, "não sobrou uma vaga") || e.detail(t).Versions[0].Status != cp.VersionRejected {
		t.Fatalf("um dia depois, desiste: %+v", run)
	}
}

func TestASandboxDeTesteQueCaiTentaMaisUmaVez(t *testing.T) {
	e := upkeepSetup(t, nil)
	e.Prov.Fail = map[string]error{"create": errors.New("sem disco")}
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.pass(t, 6)
	run := e.last(t)
	if run.State != cp.RunFailed || run.Error != "a sandbox de teste caiu antes de responder" || len(e.Prov.Specs) != 0 && len(e.Prov.Specs) != 2 {
		t.Fatalf("cai duas vezes: %+v", run)
	}
	if e.pass(t, 1); len(e.trials(t)) != 0 {
		t.Fatal("não pode sobrar sandbox")
	}
}

func TestOTesteTemPrazo(t *testing.T) {
	e := upkeepSetup(t, nil)
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.err = errors.New("relay fora do ar")
	if e.pass(t, 3); e.last(t).State != cp.RunTesting {
		t.Fatalf("uma falha do Relay não decide: %+v", e.last(t))
	}
	e.clock = 41 * time.Minute
	if e.pass(t, 1); e.last(t).State != cp.RunFailed || !strings.Contains(e.last(t).Error, "40 minutos") {
		t.Fatalf("o prazo decide: %+v", e.last(t))
	}
}

func TestUmReinicioContinuaDeOndeParou(t *testing.T) {
	e := upkeepSetup(t, nil)
	e.save(t, e.Ana, 0, onlyFiles, "")
	// A sandbox foi criada, e o processo caiu antes de anotá-la.
	e.db.Fail("MoveRun")
	if _, err := e.Blueprints.Round(t.Context()); err == nil {
		t.Fatal("a falha precisa aparecer")
	}
	e.db.Fail()
	if _, err := e.Blueprints.Round(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.Svc.Wait()
	e.restart(nil)
	e.answer(protocol.Trial{Passed: true})
	e.pass(t, 4)
	if e.detail(t).Version != 1 || len(e.Prov.Specs) != 1 {
		t.Fatalf("a mesma sandbox decide: versão %d, %d sandboxes", e.detail(t).Version, len(e.Prov.Specs))
	}
}

func TestApagarOBlueprintNoMeioDoTeste(t *testing.T) {
	e := upkeepSetup(t, nil)
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.pass(t, 2)
	if err := e.Blueprints.Delete(t.Context(), e.Ana, e.id); err != nil {
		t.Fatal(err)
	}
	if e.pass(t, 1); len(e.trials(t)) != 0 {
		t.Fatal("a sandbox de teste precisa sair com ele")
	}
}

func TestQuemSalvaTestaComAPropriaConta(t *testing.T) {
	e := upkeepSetup(t, nil)
	e.answer(protocol.Trial{Passed: true})
	e.save(t, e.Admin, 0, onlyFiles, "")
	e.pass(t, 1)
	if list := e.trials(t); len(list) != 1 || list[0].OwnerID != e.Admin.ID {
		t.Fatalf("a vaga e a conta são de quem salvou: %+v", list)
	}
	e.pass(t, 3)

	// Quem não tem conta para o repositório não usa a de ninguém.
	caio := e.Person(t, "Caio", cp.RoleAdmin)
	e.save(t, caio, 1, onlyFiles, "")
	e.answer(protocol.Trial{Step: protocol.TrialPrepare})
	e.pass(t, 1)
	if list := e.trials(t); len(list) != 1 || list[0].OwnerID != caio.ID || list[0].ConnectionID != "" {
		t.Fatalf("sem conta: %+v", list)
	}
	if e.pass(t, 1); len(e.told) != 2 { // a quem salvou e a quem fez o blueprint
		t.Fatalf("avisos: %q", e.told)
	}
}

func TestEmprestarAContaEAssumir(t *testing.T) {
	ctx, e := t.Context(), upkeepSetup(t, nil)
	mine, err := e.Blueprints.Upkeep(ctx, e.Ana, e.id)
	if err != nil || !mine.Responsible.Me || mine.ConnectionID == "" || mine.RepoURL != upkeepRepo || !mine.Editable || !mine.Test {
		t.Fatalf("quem emprestou: %+v %v", mine, err)
	}
	other, err := e.Blueprints.Upkeep(ctx, e.Admin, e.id)
	if err != nil || other.Responsible.Me || other.Responsible.Name != "Ana" || other.ConnectionID != "" || other.RepoURL == "" {
		t.Fatalf("quem edita: %+v %v", other, err)
	}
	if seen, err := e.Blueprints.Upkeep(ctx, e.Bia, e.id); err != nil || seen.Editable || seen.RepoURL != "" || seen.ConnectionID != "" {
		t.Fatalf("quem só vê: %+v %v", seen, err)
	}
	set := func(user cp.User, req blueprints.UpkeepRequest) error {
		_, err := e.Blueprints.SetUpkeep(ctx, user, e.id, req)
		return err
	}
	if err := set(e.Bia, blueprints.UpkeepRequest{}); !errors.Is(err, cp.ErrNotFound) {
		t.Errorf("quem só vê não muda: %v", err)
	}
	if err := set(e.Admin, blueprints.UpkeepRequest{Test: true, RepoURL: "https://gitlab.example.com/acme/outro"}); !errors.Is(err, cp.ErrConflict) {
		t.Errorf("o repositório não troca com a conta de outra pessoa: %v", err)
	}
	if err := set(e.Admin, blueprints.UpkeepRequest{Test: true, RepoURL: upkeepRepo, Branch: "dev", ConnectionID: mine.ConnectionID, Assume: true}); err == nil {
		t.Error("ninguém empresta a conta de outra pessoa")
	}
	if err := set(e.Admin, blueprints.UpkeepRequest{RepoURL: upkeepRepo, Branch: "dev"}); err != nil {
		t.Errorf("desligar o teste não pede a conta: %v", err)
	}
	// Nem quando a conta de quem a emprestou já não existe.
	if err := e.Store.DeleteConnection(ctx, mine.ConnectionID); err != nil {
		t.Fatal(err)
	}
	if err := set(e.Ana, blueprints.UpkeepRequest{RepoURL: upkeepRepo, Branch: "dev", ConnectionID: mine.ConnectionID}); err != nil {
		t.Errorf("a responsável sem a conta: %v", err)
	}
	if u, _ := e.Store.Upkeep(ctx, e.id); u.Test || u.ConnectionID != mine.ConnectionID {
		t.Errorf("desligar não troca a conta: %+v", u)
	}
	if err := set(e.Admin, blueprints.UpkeepRequest{Test: true, RepoURL: upkeepRepo, Assume: true}); err != nil {
		t.Fatal(err)
	}
	if u, _ := e.Store.Upkeep(ctx, e.id); u.ResponsibleID != e.Admin.ID || u.ConnectionID == mine.ConnectionID || u.RepoBranch != "" {
		t.Errorf("assumir: %+v", u)
	}
	if a := e.audited(t, "blueprint.upkeep"); len(a) != 3 || !strings.Contains(strings.Join(a, "\n"), "assumiu a manutenção") || !strings.Contains(strings.Join(a, "\n"), "teste desligado") {
		t.Errorf("auditoria: %q", a)
	}
}

func TestEventosDaManutencao(t *testing.T) {
	ctx, e := t.Context(), upkeepSetup(t, nil)
	if err := e.Store.SetWebhookPolicy(ctx, cp.WebhookPolicy{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.CreateWebhook(ctx, cp.Webhook{ID: "whk-1", Scope: cp.WebhookPersonal, OwnerID: e.Ana.ID, State: cp.WebhookActive, Events: []cp.EventType{cp.EventBlueprintUpdated, cp.EventBlueprintUpdateFailed}}, 10); err != nil {
		t.Fatal(err)
	}
	e.answer(protocol.Trial{Passed: true})
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.pass(t, 4)
	e.answer(protocol.Trial{Step: protocol.TrialChecks, Command: "npm test", ExitCode: 1, Output: "segredo"})
	e.save(t, e.Ana, 1, onlyFiles, "")
	e.pass(t, 4)
	list, err := e.Store.PageDeliveries(ctx, "whk-1", cp.PageQuery{Limit: 10})
	if err != nil || len(list) != 2 {
		t.Fatalf("entregas: %+v %v", list, err)
	}
	bodies := list[0].Body + list[1].Body
	for _, want := range []string{`"type":"blueprint.updated"`, `"type":"blueprint.update_failed"`, `"step":"test"`, `"version":2`, `"reason":"edit"`, `"id":"` + e.id + `"`} {
		if !strings.Contains(bodies, want) {
			t.Errorf("falta %s em %s", want, bodies)
		}
	}
	for _, leak := range []string{"segredo", "npm test", "Com teste"} {
		if strings.Contains(bodies, leak) {
			t.Errorf("%q não pode sair: %s", leak, bodies)
		}
	}
}

func TestRodadasComOBancoForaDoAr(t *testing.T) {
	for _, method := range []string{"UntestedVersions", "ActiveRuns", "ListSandboxes", "ListBlueprints", "ListBlueprintVersions", "GetUser", "FinishRun", "MoveRun"} {
		t.Run(method, func(t *testing.T) {
			e := upkeepSetup(t, nil)
			e.answer(protocol.Trial{Passed: true})
			e.save(t, e.Ana, 0, onlyFiles, "")
			if method == "FinishRun" {
				e.pass(t, 1)
			}
			e.db.Fail(method)
			if _, err := e.Blueprints.Round(t.Context()); !errors.Is(err, storetest.ErrInjected) {
				t.Fatalf("a falha precisa aparecer: %v", err)
			}
			e.Svc.Wait()
			e.db.Fail()
			if e.pass(t, 5); e.detail(t).Version != 1 {
				t.Fatalf("depois ela continua: %+v", e.last(t))
			}
		})
	}
}

func TestARotinaAndaMaisRapidoComUmaRodada(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := upkeepSetup(t, nil)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { e.Blueprints.Watch(ctx, time.Minute); close(done) }()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		idle := len(e.meter.routines)
		e.answer(protocol.Trial{Passed: true})
		e.save(t, e.Ana, 0, onlyFiles, "")
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if idle > 12 || e.detail(t).Version != 1 {
			t.Errorf("%d voltas paradas, versão %d", idle, e.detail(t).Version)
		}
		e.db.Fail("ActiveRuns")
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		cancel()
		<-done
		if last := e.meter.routines[len(e.meter.routines)-1]; last != cp.RoutineUpkeep+" falhou" {
			t.Errorf("a falha é medida: %s", last)
		}
	})
}

func TestVersaoSemRodada(t *testing.T) {
	ctx, e := t.Context(), upkeepSetup(t, nil)
	e.answer(protocol.Trial{Passed: true})
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.pass(t, 3)
	again := func(version int, from string) {
		t.Helper()
		if moved, err := e.Store.SetVersionStatus(ctx, e.id, version, from, cp.VersionTesting); err != nil || !moved {
			t.Fatal(moved, err)
		}
	}
	// Uma versão que perdeu a rodada volta a ser testada com a conta de quem a salvou.
	again(1, cp.VersionReady)
	e.pass(t, 3)
	if d := e.detail(t); d.Version != 1 || e.last(t).Reason != cp.RunByEdit || e.last(t).ResponsibleID != e.Ana.ID {
		t.Fatalf("testada de novo: %+v %+v", d.Versions[0], e.last(t))
	}
	// A que já foi substituída, não.
	e.save(t, e.Ana, 1, onlyFiles, "")
	e.pass(t, 3)
	again(1, cp.VersionReady)
	if e.pass(t, 1); e.detail(t).Versions[1].Status != cp.VersionRejected {
		t.Fatalf("a antiga: %+v", e.detail(t).Versions[1])
	}
	// Nem aquela de que não sobrou rodada nenhuma: não se sabe de quem é a conta.
	v := cp.BlueprintVersion{BlueprintID: e.id, Version: 3, Devcontainer: onlyFiles, Status: cp.VersionTesting, NeedsTest: true}
	if err := e.Store.CreateBlueprintVersion(ctx, v); err != nil {
		t.Fatal(err)
	}
	if e.pass(t, 1); e.detail(t).Versions[0].Status != cp.VersionRejected || e.detail(t).Version != 2 {
		t.Fatalf("sem dono: %+v", e.detail(t).Versions[0])
	}
	for _, method := range []string{"ListBlueprintVersions", "ListRuns"} {
		again(3, cp.VersionRejected)
		e.db.Fail(method)
		if _, err := e.Blueprints.Round(ctx); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
		e.db.Fail()
		e.pass(t, 1)
	}
}

func TestManutencaoComOBancoForaDoAr(t *testing.T) {
	ctx, e := t.Context(), upkeepSetup(t, nil)
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.pass(t, 1)
	run := e.last(t)
	read := func() error { _, err := e.Blueprints.Upkeep(ctx, e.Ana, e.id); return err }
	set := func() error {
		_, err := e.Blueprints.SetUpkeep(ctx, e.Ana, e.id, blueprints.UpkeepRequest{Test: true})
		return err
	}
	start := func() error {
		_, err := e.Blueprints.StartRun(ctx, e.Ana, e.id, blueprints.RunRequest{Kind: cp.RunTest})
		return err
	}
	list := func() error { _, err := e.Blueprints.Runs(ctx, e.Ana, e.id); return err }
	one := func() error { _, err := e.Blueprints.Run(ctx, e.Ana, e.id, run.ID); return err }
	cancel := func() error { return e.Blueprints.CancelRun(ctx, e.Ana, e.id, run.ID) }
	save := func() error {
		_, _, err := e.Blueprints.Update(ctx, e.Ana, e.id, blueprints.UpdateRequest{Devcontainer: onlyFiles, BaseVersion: 1})
		return err
	}
	for _, c := range []struct {
		method string
		op     func() error
	}{
		{"ListBlueprints", read},
		{"Upkeep", read},
		{"GetUser", read},
		{"ListBlueprints", set},
		{"Upkeep", set},
		{"SaveUpkeep", set},
		{"ListBlueprints", start},
		{"Upkeep", start},
		{"ListBlueprintVersions", start},
		{"ListBlueprints", list},
		{"ListRuns", list},
		{"ListBlueprints", one},
		{"GetRun", one},
		{"ListBlueprints", cancel},
		{"GetRun", cancel},
		{"ListBlueprintVersions", cancel},
		{"FinishRun", cancel},
	} {
		e.db.Fail(c.method)
		if err := c.op(); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", c.method, err)
		}
	}
	e.db.Fail()
	if err := cancel(); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"Upkeep", "ListRuns", "StartRun"} {
		e.db.Fail(method)
		if err := save(); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("salvar com %s: %v", method, err)
		}
	}
}

func TestManutencaoDeQuemNaoExiste(t *testing.T) {
	ctx, e := t.Context(), upkeepSetup(t, nil)
	auditor := e.Person(t, "Caio", cp.RoleAuditor)
	for name, err := range map[string]error{
		"ver":      second(e.Blueprints.Upkeep(ctx, e.Ana, "bp-x")),
		"mudar":    second(e.Blueprints.SetUpkeep(ctx, e.Ana, "bp-x", blueprints.UpkeepRequest{})),
		"rodar":    second(e.Blueprints.StartRun(ctx, e.Ana, "bp-x", blueprints.RunRequest{Kind: cp.RunTest})),
		"cancelar": e.Blueprints.CancelRun(ctx, e.Ana, "bp-x", "run-x"),
		"listar":   second(e.Blueprints.Runs(ctx, e.Ana, "bp-x")),
		"auditor":  second(e.Blueprints.StartRun(ctx, auditor, e.id, blueprints.RunRequest{Kind: cp.RunTest})),
	} {
		if !errors.Is(err, cp.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Quem emprestava a conta saiu: a manutenção fica sem ninguém, e não falha.
	u, _ := e.Store.Upkeep(ctx, e.id)
	u.ResponsibleID = "00000000-0000-0000-0000-0000000000ff"
	if err := e.Store.SaveUpkeep(ctx, u); err != nil {
		t.Fatal(err)
	}
	if got, err := e.Blueprints.Upkeep(ctx, e.Ana, e.id); err != nil || got.Responsible != nil || got.RepoURL == "" {
		t.Errorf("sem responsável: %+v %v", got, err)
	}
	run := cp.BlueprintRun{ID: "run-1", BlueprintID: e.id, Kind: cp.RunTest, Reason: cp.RunByHand, State: cp.RunWaiting, ResponsibleID: u.ResponsibleID, CreatedAt: time.Now()}
	if err := e.Store.StartRun(ctx, run, nil); err != nil {
		t.Fatal(err)
	}
	if e.pass(t, 1); e.last(t).State != cp.RunFailed || !strings.Contains(e.last(t).Error, "não está mais na plataforma") {
		t.Errorf("rodada de quem saiu: %+v", e.last(t))
	}
}

func second[T any](_ T, err error) error { return err }

func TestAListaDizOQuePedeAtencao(t *testing.T) {
	ctx, e := t.Context(), upkeepSetup(t, nil)
	attention := func(user cp.User) string {
		t.Helper()
		out, err := e.Blueprints.Attention(ctx, user, []cp.Blueprint{e.detail(t).Blueprint})
		if err != nil {
			t.Fatal(err)
		}
		return out[e.id]
	}
	if got := attention(e.Ana); got != "" {
		t.Fatalf("nada a fazer: %q", got)
	}
	e.answer(protocol.Trial{Step: protocol.TrialChecks, Command: "npm test", ExitCode: 1})
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.pass(t, 3)
	if attention(e.Ana) != blueprints.AttentionRejected || attention(e.Bia) != "" {
		t.Fatalf("só quem edita vê: %q %q", attention(e.Ana), attention(e.Bia))
	}
	u, _ := e.Store.Upkeep(ctx, e.id)
	u.PausedReason = "a conta de código foi removida"
	if err := e.Store.SaveUpkeep(ctx, u); err != nil {
		t.Fatal(err)
	}
	if got := attention(e.Ana); got != blueprints.AttentionPaused {
		t.Fatalf("a pausa vem antes: %q", got)
	}
	for _, method := range []string{"RejectedBlueprints", "ListUpkeep"} {
		e.db.Fail(method)
		if _, err := e.Blueprints.Attention(ctx, e.Ana, nil); !errors.Is(err, storetest.ErrInjected) {
			t.Errorf("%s: %v", method, err)
		}
	}
	e.db.Fail()
}

// Sem vaga, o teste espera até 24 horas e então diz por quê.
func TestTesteSemVagaDesisteEm24Horas(t *testing.T) {
	e := upkeepSetup(t, nil)
	l := e.Svc.DefaultLimits()
	l.RunningPerUser = 1 // o teste só usa a vaga que sobra além dele
	if err := e.Store.SetLimits(t.Context(), &l); err != nil {
		t.Fatal(err)
	}
	e.save(t, e.Ana, 0, onlyFiles, "")
	e.pass(t, 2)
	if run := e.last(t); run.State != cp.RunWaiting || len(e.trials(t)) != 0 {
		t.Fatalf("espera a vaga: %+v", run)
	}
	e.clock = 25 * time.Hour
	e.pass(t, 1)
	if run := e.last(t); run.State != cp.RunFailed || run.Error != "não sobrou uma vaga entre as sandboxes em 24 horas" {
		t.Errorf("%+v", run)
	}
}
