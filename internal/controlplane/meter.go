package controlplane

import (
	"context"
	"time"
)

// Operações medidas nas sandboxes.
const (
	OperationCreate  = "create"
	OperationResume  = "resume"
	OperationSuspend = "suspend"
	OperationDelete  = "delete"
)

// Rotinas periódicas do ciclo de vida das sandboxes.
const (
	RoutineIdle        = "idle_suspend"
	RoutineRepoBases   = "repo_bases"
	RoutineAgentImages = "agent_images"
	RoutineAlerts      = "alerts"
	RoutineReclaim     = "reclaim"
	RoutineLost        = "lost_containers"
	RoutineUsage       = "usage"
	RoutineBudgets     = "budgets"
	RoutineImages      = "images"
	RoutineImageScans  = "image_scans"
	// RoutineImageCleanup relata e apaga as imagens sem uso.
	RoutineImageCleanup = "image_cleanup"
	RoutineUpkeep       = "blueprint_upkeep"
	RoutineNetwork      = "network"
	RoutinePrints       = "prints"
	RoutineRetention    = "retention"
	RoutineDirectory    = "scim"
	RoutineSplits       = "splits"
)

// Meter recebe as medidas do domínio. Os nomes são os das constantes acima:
// nenhuma medida leva dado de pessoa, de sandbox ou de repositório.
type Meter interface {
	// SandboxOperation recebe quanto levou uma operação e a falha dela, se houve.
	SandboxOperation(operation string, took time.Duration, err error)
	// Routine recebe o fim de uma rodada de uma rotina periódica.
	Routine(name string, err error)
	// Decision recebe cada decisão que a plataforma tomou sozinha.
	Decision(name string)
}

// Decisões automáticas.
const (
	DecisionSuspendIdle = "suspend_idle" // ninguém usava
	DecisionSuspendDone = "suspend_done" // a tarefa terminou
	DecisionNotice      = "delete_notice"
	DecisionHold        = "delete_hold" // há trabalho não enviado, ou não se sabe
	DecisionDelete      = "delete_forgotten"
	DecisionDeleteDone  = "delete_done"
	DecisionWait        = "task_wait" // a tarefa espera uma vaga
	DecisionLost        = "container_lost"
	DecisionStopped     = "container_stopped"   // desligado por fora: vira suspensa
	DecisionRecovered   = "container_recovered" // refeito ao retomar
	// DecisionBudgetNotice é sobre um time: ele chegou perto da verba do mês, ou a atingiu.
	DecisionBudgetNotice = "budget_notice"
	// DecisionBudgetBlock é o que a automação não fez porque o time atingiu a verba.
	DecisionBudgetBlock = "budget_block"
)

// Decisions são todas: as de uma sandbox, na ordem em que ela passa por elas, e as
// de um time.
var Decisions = []string{
	DecisionSuspendIdle, DecisionSuspendDone, DecisionNotice, DecisionHold, DecisionDelete, DecisionDeleteDone, DecisionWait,
	DecisionLost, DecisionStopped, DecisionRecovered, DecisionBudgetNotice, DecisionBudgetBlock,
}

type noMeter struct{}

func (noMeter) SandboxOperation(string, time.Duration, error) {}
func (noMeter) Routine(string, error)                         {}
func (noMeter) Decision(string)                               {}

// UseMeter liga as medidas. Chame antes de começar a atender.
func (s *Service) UseMeter(m Meter) { s.meter = m }

// operationOf é a operação que termina a partir de cada estado.
var operationOf = map[SandboxState]string{
	StateProvisioning: OperationCreate, StateResuming: OperationResume,
	StateSuspending: OperationSuspend, StateDeleting: OperationDelete,
}

func (s *Service) measure(from SandboxState, start time.Time, err error) {
	s.meter.SandboxOperation(operationOf[from], time.Since(start), err)
}

// routineDone mede uma rodada e registra a falha. O desligamento não é falha.
func (s *Service) routineDone(ctx context.Context, name, failure string, err error) {
	if ctx.Err() != nil {
		return
	}
	s.meter.Routine(name, err)
	if err != nil {
		s.log.Warn(failure, "erro", err)
	}
}
