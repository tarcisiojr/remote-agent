package telemetry

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/gitlab"
	"remote-agents/internal/controlplane/health"
	"remote-agents/internal/controlplane/pgstore"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/secrets"
	"remote-agents/internal/controlplane/webhooks"
	"remote-agents/internal/metrics"
)

var (
	quiet = slog.New(slog.DiscardHandler)
	errX  = errors.New("falhou em https://git.example.com/ana/segredo")
)

type fixture struct {
	*Telemetry
	reg *metrics.Registry
}

func setup() fixture {
	reg := metrics.New("controlplane", "dev")
	return fixture{New(reg), reg}
}

func (f fixture) scrape(t *testing.T) string {
	t.Helper()
	addr, err := f.reg.Start(t.Context(), "127.0.0.1:0", "", quiet)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get("http://" + addr.String() + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}

// has confere as séries, escritas sem o prefixo e sem o rótulo component.
func (f fixture) has(t *testing.T, lines ...string) {
	t.Helper()
	body := strings.NewReplacer(`component="controlplane",`, "", `{component="controlplane"}`, "").Replace(f.scrape(t))
	for _, line := range lines {
		if !strings.Contains(body, "remote_agents_"+line+"\n") {
			t.Errorf("falta %s", line)
		}
	}
	if strings.Contains(body, "git.example.com") {
		t.Error("texto de erro nas métricas")
	}
}

type brokenKV struct{ err error }

func (b brokenKV) Read(context.Context, string) (map[string]string, error) { return nil, b.err }
func (b brokenKV) Write(context.Context, string, map[string]string) error  { return b.err }
func (b brokenKV) Create(context.Context, string, map[string]string) (bool, error) {
	return false, b.err
}
func (b brokenKV) Delete(context.Context, string) error { return b.err }

func TestCofre(t *testing.T) {
	f, ctx := setup(), context.Background()
	kv := f.KV(secrets.NewMemory())
	if err := kv.Write(ctx, "a", map[string]string{"k": "v"}); err != nil {
		t.Fatal(err)
	}
	if data, err := kv.Read(ctx, "a"); err != nil || data["k"] != "v" {
		t.Fatalf("%v %v", data, err)
	}
	if created, err := kv.Create(ctx, "a", map[string]string{"k": "w"}); err != nil || created {
		t.Fatalf("o que existe não é trocado: %v %v", created, err)
	}
	if err := kv.Delete(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.KV(brokenKV{errX}).Read(ctx, "a"); !errors.Is(err, errX) || err.Error() != errX.Error() {
		t.Fatalf("o erro precisa chegar igual: %v", err)
	}
	_ = f.KV(brokenKV{context.Canceled}).Write(ctx, "a", nil) // quem pediu desistiu
	if strings.Contains(f.scrape(t), "vault_token_renewed ") {
		t.Error("sem renovação, não há o que dizer")
	}
	f.VaultRenewed(true)
	f.has(t, `vault_token_renewed 1`, `vault_requests_total{operation="renew",result="ok"} 1`)
	f.VaultRenewed(false)
	f.has(t, `vault_token_renewed 0`)
	f.has(t, `vault_requests_total{operation="read",result="ok"} 1`, `vault_requests_total{operation="read",result="error"} 1`,
		`vault_requests_total{operation="write",result="ok"} 2`, `vault_requests_total{operation="write",result="error"} 0`,
		`vault_requests_total{operation="delete",result="ok"} 1`, `vault_requests_total{operation="renew",result="error"} 1`)
}

func TestProviderDizDeQuemEOEndereco(t *testing.T) {
	f, ctx := setup(), context.Background()
	if _, err := f.Provider(plainProvider{cptest.NewProvider()}).(provider.CallerFinder).Endpoints(ctx, "net"); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("quem não sabe diz que não sabe: %v", err)
	}
	fake := cptest.NewProvider()
	fake.Reachable = []provider.Endpoint{{IPs: []string{"10.0.0.2"}, Sandbox: "sbx-a"}}
	p := f.Provider(fake).(provider.CallerFinder)
	if list, err := p.Endpoints(ctx, "net"); err != nil || len(list) != 1 || list[0].Sandbox != "sbx-a" {
		t.Fatalf("%+v %v", list, err)
	}
	fake.Fail["endpoints"] = errX
	if _, err := p.Endpoints(ctx, "net"); !errors.Is(err, errX) {
		t.Fatalf("a falha passa: %v", err)
	}
}

// plainProvider só tem o que todo provider tem.
type plainProvider struct{ provider.Provider }

func TestProvider(t *testing.T) {
	f, ctx := setup(), context.Background()
	fake := cptest.NewProvider()
	p := f.Provider(fake)
	if _, ok := p.(provider.ImageBuilder); ok {
		t.Fatal("o original não constrói imagens")
	}
	ref, err := p.Create(ctx, provider.Spec{SandboxID: "sbx-1"})
	if err != nil {
		t.Fatal(err)
	}
	_ = p.Start(ctx, ref, provider.Size{})
	_ = p.Stop(ctx, ref)
	if up, err := p.Running(ctx, ref); up || err != nil {
		t.Fatalf("parada: %v %v", up, err)
	}
	_ = p.CopyVolume(ctx, "i", "a", "b")
	_ = p.SnapshotVolume(ctx, "i", "a", "b")
	_ = p.DeleteVolume(ctx, "v")
	_ = p.Delete(ctx, ref)
	fake.Instant = true
	if !p.InstantCopy() {
		t.Error("InstantCopy não passou")
	}

	built := errX
	b, ok := f.Provider(&cptest.Builder{Provider: fake, Build: func(provider.BuildRequest, io.Writer) error { return built }}).(provider.ImageBuilder)
	if !ok || !b.CanBuild() || b.ImageName("x") != "x" {
		t.Fatal("o original constrói imagens")
	}
	if _, err := b.BuildImage(ctx, provider.BuildRequest{}, io.Discard); !errors.Is(err, errX) {
		t.Fatal(err)
	}
	built = provider.ErrNotFound
	_, _ = b.BuildImage(ctx, provider.BuildRequest{}, io.Discard)
	built = nil
	image, err := b.BuildImage(ctx, provider.BuildRequest{Tag: "x"}, io.Discard)
	if digest, resolveErr := b.ResolveImage(ctx, "x"); errors.Join(err, resolveErr) != nil || digest != image.Digest || b.ImageRef("x", digest) != "x@"+digest {
		t.Fatalf("digest: %+v %q %v", image, digest, err)
	}
	_ = b.RemoveImage(ctx, "x")
	scanner := b.(provider.ImageScanner)
	if _, err := scanner.ScanImage(ctx, "x"); err != nil || !scanner.CanScan() {
		t.Fatal(err)
	}
	if _, err := scanner.UpdateScanDB(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ListImages(ctx); err != nil {
		t.Fatal(err)
	}
	compactor := b.(provider.RegistryCompactor)
	if err := compactor.CompactRegistry(ctx, func() error { return nil }); err != nil || compactor.CanCompact() || compactor.OnRegistry() {
		t.Fatal(err)
	}
	if err := compactor.StartRegistry(ctx); err != nil {
		t.Fatal(err)
	}
	if kept, err := compactor.HasLayer(ctx, "x", "y"); err != nil || kept {
		t.Fatal(err)
	}
	var want []string
	for _, op := range []string{"create", "start", "stop", "running", "copy_volume", "snapshot_volume", "delete_volume", "delete", "build_image", "resolve_image", "remove_image", "scan_image", "update_scan_db", "list_images", "compact_registry", "start_registry", "has_layer"} {
		want = append(want, `provider_requests_total{operation="`+op+`",result="ok"} 1`)
	}
	f.has(t, append(want, `provider_requests_total{operation="build_image",result="error"} 1`, `provider_requests_total{operation="build_image",result="refused"} 1`)...)
}

func TestServidorDeCodigo(t *testing.T) {
	f, ctx := setup(), context.Background()
	status := http.StatusOK
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"username":"ana"}`)
	}))
	client := gitlab.NewWithHTTP(f.HTTPClient(scm.GitLab))
	call := func() { _, _ = client.CurrentUser(ctx, ts.URL, "token") }
	for _, status = range []int{200, 401, 429, 503} {
		call()
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, _ = client.CurrentUser(canceled, ts.URL, "token")
	ts.Close()
	call()
	f.has(t, `scm_requests_total{provider="gitlab",result="ok"} 1`, `scm_requests_total{provider="gitlab",result="refused"} 2`,
		`scm_requests_total{provider="gitlab",result="error"} 3`, `scm_requests_total{provider="github",result="error"} 0`)
}

func TestOperacoesDasSandboxesComMotivoDeListaFixa(t *testing.T) {
	f, ctx := setup(), context.Background()
	f.SandboxOperation(cp.OperationCreate, 3*time.Second, nil)
	_, vault := f.KV(brokenKV{errX}).Read(ctx, "a")
	fake := cptest.NewProvider()
	fake.Fail["start"] = errX
	prov := f.Provider(fake).Start(ctx, "r", provider.Size{})
	for _, err := range []error{context.DeadlineExceeded, vault, provider.ErrDockerUnavailable, provider.ErrNotFound, prov, errX} {
		f.SandboxOperation(cp.OperationResume, time.Second, err)
	}
	lines := []string{`sandbox_operation_duration_seconds_count{operation="create"} 1`, `sandbox_operation_duration_seconds_bucket{operation="create",le="5"} 1`}
	for _, reason := range []string{reasonTimeout, reasonVault, reasonDocker, reasonMissing, reasonProvider, metrics.Other} {
		lines = append(lines, `sandbox_operation_failures_total{operation="resume",reason="`+reason+`"} 1`)
	}
	f.has(t, lines...)
}

func TestRotinasDaAutomacao(t *testing.T) {
	f, ctx := setup(), context.Background()
	_, faulty := cptest.SetupFaulty(t, nil)
	store := f.AutomationStore(faulty)
	if _, err := store.DueSchedules(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	faulty.Fail("DueSchedules", "DoneTasks")
	if _, err := store.DueSchedules(ctx, time.Now()); err == nil {
		t.Fatal("a falha do banco precisa chegar")
	}
	_, _ = store.DoneTasks(ctx)
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	_, _ = store.DoneTasks(stopped) // o desligamento não é falha
	f.has(t, `routine_failures_total{routine="schedules"} 1`, `routine_failures_total{routine="done_tasks"} 1`)
}

type fakeStats struct {
	stats cp.Stats
	err   error
	calls int
}

func (s *fakeStats) Stats(context.Context) (cp.Stats, error) { s.calls++; return s.stats, s.err }
func (s *fakeStats) PoolStats() pgstore.PoolStats {
	return pgstore.PoolStats{InUse: 3, Idle: 1, Max: 10, Waits: 4}
}

func TestContagensDependenciasEConexoes(t *testing.T) {
	f := setup()
	stats := &fakeStats{stats: cp.Stats{
		Sandboxes: map[cp.SandboxState]int{cp.StateRunning: 2, "estado-novo": 1},
		Tasks:     map[cp.TaskGroup]int{{State: cp.TaskFailed, Source: cp.ProviderGitHub}: 5}, SchedulerLag: 90 * time.Second, WebhookLag: 30 * time.Second, NetworkIdentity: cp.IdentityFailing, NetworkRequests: 4, NetworkNarrowed: true,
	}}
	checks := health.New(quiet, health.Check{Name: Reserve, Probe: func(context.Context) error { return errors.New("sem reserva") }}, health.Check{Name: Database, Probe: func(context.Context) error { return nil }},
		health.Check{Name: Relay, Probe: func(context.Context) error { return errX }}, health.Check{Name: RelayRoute, Probe: func(context.Context) error { return errX }})
	f.Collect(Sources{Stats: stats, Health: checks, TokenTTL: func(context.Context) (time.Duration, bool, error) { return time.Hour, true, nil }}, quiet)
	f.has(t, `sandboxes{state="running"} 2`, `sandboxes{state="failed"} 0`, `sandboxes{state="other"} 1`,
		`tasks{source="github",state="failed"} 5`, `scheduler_lag_seconds 90`, `webhook_queue_lag_seconds 30`, `network_identity_ok 0`, `network_requests_pending 4`, `network_lists_in_use 1`,
		`db_pool_connections{state="in_use"} 3`, `db_pool_connections{state="idle"} 1`, `db_pool_max_connections 10`, `db_pool_waits_total 4`,
		`dependency_up{dependency="database"} 1`, `dependency_up{dependency="relay"} 0`, `dependency_up{dependency="relay_route"} 0`, `vault_token_ttl_seconds 3600`)
	f.scrape(t)
	if stats.calls != 1 {
		t.Errorf("%d consultas ao banco em duas coletas seguidas", stats.calls)
	}
}

func TestIdentificacaoNasMetricas(t *testing.T) {
	for state, want := range map[string]string{cp.IdentityOK: `
remote_agents_network_identity_ok{component="controlplane"} 1`, cp.IdentityUnknown: ""} {
		f := setup()
		f.Collect(Sources{Stats: &fakeStats{stats: cp.Stats{NetworkIdentity: state}}, Health: health.New(quiet)}, quiet)
		body := f.scrape(t)
		if has := strings.Contains(body, "\nremote_agents_network_identity_ok"); has != (want != "") || !strings.Contains(body, want) {
			t.Errorf("%s: %v", state, has)
		}
	}
}

func TestFonteForaNaoPublicaValorVelho(t *testing.T) {
	for name, ttl := range map[string]func(context.Context) (time.Duration, bool, error){
		"sem cofre":        nil,
		"token sem prazo":  func(context.Context) (time.Duration, bool, error) { return 0, false, nil },
		"cofre fora do ar": func(context.Context) (time.Duration, bool, error) { return 0, false, errX },
	} {
		f := setup()
		stats := &fakeStats{err: errX}
		f.Collect(Sources{Stats: stats, Health: health.New(quiet), TokenTTL: ttl}, quiet)
		body := f.scrape(t)
		f.scrape(t)
		if strings.Contains(body, "\nremote_agents_sandboxes{") || strings.Contains(body, "\nremote_agents_vault_token_ttl_seconds") {
			t.Errorf("%s: valor publicado sem leitura", name)
		}
		if stats.calls != 1 {
			t.Errorf("%s: a falha também precisa de intervalo, %d consultas", name, stats.calls)
		}
	}
}

func TestEntregasDosWebhooks(t *testing.T) {
	f := setup()
	f.WebhookDelivery(webhooks.ResultDelivered, 200*time.Millisecond)
	f.WebhookDelivery(webhooks.ResultDiscarded, 0) // nem saiu
	f.has(t, `webhook_deliveries_total{result="delivered"} 1`, `webhook_deliveries_total{result="discarded"} 1`, `webhook_delivery_duration_seconds_count 1`)
}

func TestLimpezaDasImagensNaMetrica(t *testing.T) {
	f := setup()
	f.ImagesRemoved(2)
	f.ImagesRemoved(3)
	f.ImageLeftovers(12, 18e9)
	f.RegistryStopped(true)
	f.has(t, `images_removed_total 5`, `image_leftovers 12`, `image_leftover_bytes 1.8e+10`, `registry_stopped 1`)
	f.RegistryStopped(false)
	f.has(t, `registry_stopped 0`)
}
