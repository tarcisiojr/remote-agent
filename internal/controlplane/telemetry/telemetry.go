// Package telemetry liga o control plane às métricas. O que dá para medir por
// fora fica em decoradores do cofre, do provider, dos servidores de código e do
// banco: os pacotes do domínio não sabem que são medidos.
package telemetry

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/health"
	"remote-agents/internal/controlplane/pgstore"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/controlplane/toolhook"
	"remote-agents/internal/controlplane/webhooks"
	"remote-agents/internal/metrics"
)

// Resultados de uma chamada a uma dependência.
const (
	resultOK = "ok"
	// resultRefused é a recusa que depende da pessoa (o token dela não pode, a
	// issue não existe): não indica a dependência fora do ar.
	resultRefused = "refused"
	resultError   = "error"
)

// Motivos de uma operação de sandbox falhar.
const (
	reasonTimeout  = "timeout"
	reasonVault    = "vault"
	reasonDocker   = "docker_unavailable"
	reasonMissing  = "missing_resource"
	reasonProvider = "provider"
)

// Rotinas da automação, medidas pelo que elas leem do banco.
const (
	routineSchedules = "schedules"
	routineDoneTasks = "done_tasks"
)

// Dependências conferidas pelo health.Checker.
const (
	Database = "database"
	Vault    = "vault"
	Relay    = "relay"
)

var (
	operationBuckets = []float64{.5, 1, 2.5, 5, 10, 20, 30, 60, 120, 300, 600}

	deliveryBuckets = []float64{.05, .1, .25, .5, 1, 2.5, 5, 10}

	runBuckets = []float64{30, 60, 120, 300, 600, 1200, 2400, 3600, 7200, 21600, 86400}

	runKinds = []string{cp.RunTest, cp.RunImage, cp.RunWorkspace}

	sandboxStates = []string{
		string(cp.StateProvisioning), string(cp.StateRunning), string(cp.StateSuspending), string(cp.StateSuspended),
		string(cp.StateResuming), string(cp.StateDeleting), string(cp.StateFailed),
	}
	taskStates  = []string{cp.TaskWaiting, cp.TaskStarting, cp.TaskRunning, cp.TaskFailed, cp.TaskCanceled, cp.TaskDone}
	taskSources = []string{cp.ProviderGitLab, cp.ProviderGitHub, cp.ProviderSchedule, toolhook.Grafana, toolhook.Datadog, toolhook.Custom}
)

// Telemetry são as medidas do control plane. Implementa cp.Meter.
type Telemetry struct {
	reg       *metrics.Registry
	routines  *metrics.Routines
	took      *metrics.Durations
	failures  *metrics.Counter
	decisions *metrics.Counter
	vault     *metrics.Counter
	providers *metrics.Counter
	servers   *metrics.Counter
	hooks     *metrics.Counter
	hooksTook *metrics.Durations
	forged    *metrics.Counter
	scans     *metrics.Counter
	scansTook *metrics.Durations
	removed   *metrics.Counter
	leftovers atomic.Pointer[leftovers]
	stopped   atomic.Bool // o registry está parado para recuperar o disco
	runs      *metrics.Counter
	runsTook  *metrics.Durations
	scanDB    atomic.Int64 // de quando é a base de falhas, em segundos; 0 sem ela
	// O que Watch dos blueprints contou na última passada.
	runsWaiting, upkeepPaused atomic.Int64
	renewed                   atomic.Pointer[bool] // a última renovação do token do cofre; nil antes da primeira
}

var _ cp.Meter = (*Telemetry)(nil)

// New cria as medidas em reg.
func New(reg *metrics.Registry) *Telemetry {
	operation := metrics.Label{Name: "operation", Values: []string{cp.OperationCreate, cp.OperationResume, cp.OperationSuspend, cp.OperationDelete}}
	t := &Telemetry{
		reg:      reg,
		routines: reg.Routines(cp.RoutineIdle, cp.RoutineRepoBases, cp.RoutineAgentImages, cp.RoutineAlerts, cp.RoutineReclaim, cp.RoutineLost, cp.RoutineUsage, cp.RoutineBudgets, cp.RoutineImages, cp.RoutineImageScans, cp.RoutineImageCleanup, cp.RoutineUpkeep, cp.RoutineNetwork, cp.RoutinePrints, cp.RoutineRetention, cp.RoutineDirectory, cp.RoutineSplits, webhooks.Routine, routineSchedules, routineDoneTasks),
		took:     reg.Durations("sandbox_operation_duration_seconds", "Duração das operações de sandbox que deram certo.", operationBuckets, operation),
		failures: reg.Counter("sandbox_operation_failures_total", "Operações de sandbox que falharam, por motivo.", operation,
			metrics.Label{Name: "reason", Values: []string{reasonTimeout, reasonVault, reasonDocker, reasonMissing, reasonProvider, metrics.Other}}),
		decisions: reg.Counter("lifecycle_decisions_total", "Decisões que a plataforma tomou sozinha.",
			metrics.Label{Name: "decision", Values: cp.Decisions}),
		vault: reg.Counter("vault_requests_total", "Chamadas ao cofre de segredos.",
			metrics.Label{Name: "operation", Values: []string{"read", "write", "delete", "renew"}}, metrics.Label{Name: "result", Values: []string{resultOK, resultError}}),
		providers: reg.Counter("provider_requests_total", "Chamadas a quem roda as sandboxes (Docker ou Kubernetes).",
			metrics.Label{Name: "operation", Values: []string{"create", "recreate", "find", "start", "stop", "delete", "delete_volume", "volume_exists", "running", "stopped", "copy_volume", "snapshot_volume", "build_image", "resolve_image", "remove_image", "scan_image", "update_scan_db", "list_images", "compact_registry", "start_registry", "has_layer"}},
			metrics.Label{Name: "result", Values: []string{resultOK, resultRefused, resultError}}),
		servers: reg.Counter("scm_requests_total", "Chamadas à API dos servidores de código.",
			metrics.Label{Name: "provider", Values: []string{scm.GitLab, scm.GitHub}}, metrics.Label{Name: "result", Values: []string{resultOK, resultRefused, resultError}}),
		hooks: reg.Counter("webhook_deliveries_total", "Tentativas de entrega dos webhooks de saída.",
			metrics.Label{Name: "result", Values: []string{webhooks.ResultDelivered, webhooks.ResultRetry, webhooks.ResultFailed, webhooks.ResultDiscarded}}),
		forged: reg.Counter("image_signature_refused_total", "Imagens recusadas porque a assinatura não confere."),
		scans: reg.Counter("image_scans_total", "Verificações de imagem, por resultado.",
			metrics.Label{Name: "result", Values: []string{cp.ScanDone, cp.ScanUnverified}}),
		removed:   reg.Counter("images_removed_total", "Imagens sem uso que a limpeza apagou."),
		scansTook: reg.Durations("image_scan_duration_seconds", "Duração das verificações de imagem.", operationBuckets),
		runs: reg.Counter("blueprint_runs_total", "Rodadas da manutenção dos blueprints, por resultado.",
			metrics.Label{Name: "kind", Values: runKinds}, metrics.Label{Name: "reason", Values: []string{cp.RunByEdit, cp.RunBySchedule, cp.RunByFix, cp.RunByHand}},
			metrics.Label{Name: "result", Values: []string{cp.RunDone, cp.RunFailed, cp.RunCanceled, cp.RunSkipped}}),
		runsTook:  reg.Durations("blueprint_run_duration_seconds", "Duração das rodadas da manutenção dos blueprints, com a espera por uma vaga.", runBuckets, metrics.Label{Name: "kind", Values: runKinds}),
		hooksTook: reg.Durations("webhook_delivery_duration_seconds", "Duração das tentativas de entrega dos webhooks que chegaram a ser feitas.", deliveryBuckets),
	}
	reg.Read([]metrics.Family{
		{Name: "image_scan_db_timestamp_seconds", Help: "De quando é a base de falhas em uso; ausente sem ela."},
	}, func() []metrics.Sample {
		at := t.scanDB.Load()
		if at == 0 {
			return nil
		}
		return []metrics.Sample{{Name: "image_scan_db_timestamp_seconds", Value: float64(at)}}
	})
	reg.Read([]metrics.Family{
		{Name: "registry_stopped", Help: "1 enquanto o registry do cluster está parado para recuperar o disco."},
		{Name: "image_leftovers", Help: "Imagens sem uso na última lista; 0 com a limpeza desligada."},
		{Name: "image_leftover_bytes", Help: "Quanto as imagens sem uso ocupam, em bytes; 0 com a limpeza desligada."},
	}, t.readCleanup)
	reg.Read([]metrics.Family{
		{Name: "blueprint_runs_waiting", Help: "Rodadas da manutenção dos blueprints que esperam uma vaga."},
		{Name: "blueprint_upkeep_paused", Help: "Blueprints cuja atualização automática parou."},
	}, func() []metrics.Sample {
		return []metrics.Sample{
			{Name: "blueprint_runs_waiting", Value: float64(t.runsWaiting.Load())},
			{Name: "blueprint_upkeep_paused", Value: float64(t.upkeepPaused.Load())},
		}
	})
	reg.Read([]metrics.Family{
		{Name: "vault_token_renewed", Help: "1 se a última renovação do token do cofre deu certo, 0 se falhou; ausente antes da primeira."},
	}, func() []metrics.Sample {
		ok := t.renewed.Load()
		if ok == nil {
			return nil
		}
		value := 0.0
		if *ok {
			value = 1
		}
		return []metrics.Sample{{Name: "vault_token_renewed", Value: value}}
	})
	return t
}

// SandboxOperation implementa cp.Meter.
func (t *Telemetry) SandboxOperation(operation string, took time.Duration, err error) {
	if err != nil {
		t.failures.Inc(operation, reasonOf(err))
		return
	}
	t.took.Observe(took, operation)
}

// Routine implementa cp.Meter.
func (t *Telemetry) Routine(name string, err error) { t.routines.Done(name, err) }

// Decision implementa cp.Meter.
func (t *Telemetry) Decision(name string) { t.decisions.Inc(name) }

// WebhookDelivery implementa webhooks.Meter. O destino não vira rótulo: seriam
// tantas séries quantos webhooks.
func (t *Telemetry) WebhookDelivery(result string, took time.Duration) {
	t.hooks.Inc(result)
	if took > 0 {
		t.hooksTook.Observe(took)
	}
}

// SignatureRefused implementa images.Meter.
func (t *Telemetry) SignatureRefused() { t.forged.Inc() }

// ImageScanned implementa images.Meter.
func (t *Telemetry) ImageScanned(result string, took time.Duration) {
	t.scans.Inc(result)
	t.scansTook.Observe(took)
}

// BlueprintRun implementa blueprints.Meter.
func (t *Telemetry) BlueprintRun(kind, reason, result string, took time.Duration) {
	t.runs.Inc(kind, reason, result)
	t.runsTook.Observe(took, kind)
}

// BlueprintUpkeep implementa blueprints.Meter.
func (t *Telemetry) BlueprintUpkeep(waiting, paused int) {
	t.runsWaiting.Store(int64(waiting))
	t.upkeepPaused.Store(int64(paused))
}

// ScanDB implementa images.Meter.
func (t *Telemetry) ScanDB(at time.Time) { t.scanDB.Store(at.Unix()) }

// leftovers são as imagens sem uso da última lista.
type leftovers struct {
	count int
	bytes int64
}

// ImagesRemoved implementa images.Meter.
func (t *Telemetry) ImagesRemoved(count int) {
	for range count {
		t.removed.Inc()
	}
}

// ImageLeftovers implementa images.Meter.
func (t *Telemetry) ImageLeftovers(count int, bytes int64) {
	t.leftovers.Store(&leftovers{count, bytes})
}

// RegistryStopped implementa images.Meter.
func (t *Telemetry) RegistryStopped(stopped bool) { t.stopped.Store(stopped) }

// readCleanup são as medidas da limpeza das imagens, a cada coleta.
func (t *Telemetry) readCleanup() []metrics.Sample {
	stopped := 0.0
	if t.stopped.Load() {
		stopped = 1
	}
	out := []metrics.Sample{{Name: "registry_stopped", Value: stopped}}
	if left := t.leftovers.Load(); left != nil {
		out = append(out, metrics.Sample{Name: "image_leftovers", Value: float64(left.count)}, metrics.Sample{Name: "image_leftover_bytes", Value: float64(left.bytes)})
	}
	return out
}

// VaultRenewed registra o resultado de uma renovação do token do cofre. O estado
// fica à parte do contador: a primeira renovação é na partida, antes da primeira
// coleta, e um contador que já nasce em 1 não mostra aumento.
func (t *Telemetry) VaultRenewed(ok bool) {
	t.renewed.Store(&ok)
	result := resultOK
	if !ok {
		result = resultError
	}
	t.vault.Inc("renew", result)
}

// reasonOf escolhe o motivo numa lista fixa: a mensagem do erro traz nomes e
// endereços, e fica só nos registros.
func reasonOf(err error) string {
	var vault *vaultError
	var prov *providerError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return reasonTimeout
	case errors.As(err, &vault):
		return reasonVault
	case errors.Is(err, provider.ErrDockerUnavailable):
		return reasonDocker
	case errors.Is(err, provider.ErrNotFound):
		return reasonMissing
	case errors.As(err, &prov):
		return reasonProvider
	}
	return metrics.Other
}

// scmTimeout é o prazo de cada chamada, o mesmo do cliente padrão de scm.
const scmTimeout = 15 * time.Second

// HTTPClient é o cliente das chamadas a um servidor de código, com as medidas.
func (t *Telemetry) HTTPClient(server string) *http.Client {
	return &http.Client{Timeout: scmTimeout, Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
		resp, err := http.DefaultTransport.RoundTrip(r)
		result := resultOK
		switch {
		case err != nil && errors.Is(err, context.Canceled):
			result = resultRefused
		case err != nil || resp.StatusCode >= http.StatusInternalServerError || resp.StatusCode == http.StatusTooManyRequests:
			result = resultError
		case resp.StatusCode >= http.StatusBadRequest:
			result = resultRefused
		}
		t.servers.Inc(server, result)
		return resp, err
	})}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Sources é o que as medidas consultam a cada coleta.
type Sources struct {
	Stats interface {
		Stats(ctx context.Context) (cp.Stats, error)
		PoolStats() pgstore.PoolStats
	}
	Health *health.Checker
	// TokenTTL é a validade do token do cofre; nil sem cofre.
	TokenTTL func(ctx context.Context) (time.Duration, bool, error)
}
