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
)

// Meter recebe as medidas do domínio. Os nomes são os das constantes acima:
// nenhuma medida leva dado de pessoa, de sandbox ou de repositório.
type Meter interface {
	// SandboxOperation recebe quanto levou uma operação e a falha dela, se houve.
	SandboxOperation(operation string, took time.Duration, err error)
	// Routine recebe o fim de uma rodada de uma rotina periódica.
	Routine(name string, err error)
}

type noMeter struct{}

func (noMeter) SandboxOperation(string, time.Duration, error) {}
func (noMeter) Routine(string, error)                         {}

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
