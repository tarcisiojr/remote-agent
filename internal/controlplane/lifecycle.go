package controlplane

import "fmt"

// SandboxState é o estado do ciclo de vida de uma sandbox.
type SandboxState string

const (
	StateProvisioning SandboxState = "provisioning"
	StateRunning      SandboxState = "running"
	StateSuspending   SandboxState = "suspending"
	StateSuspended    SandboxState = "suspended"
	StateResuming     SandboxState = "resuming"
	StateDeleting     SandboxState = "deleting"
	StateFailed       SandboxState = "failed"
)

// Event é o que faz uma sandbox mudar de estado.
type Event string

const (
	EventSucceeded Event = "succeeded" // a operação em andamento terminou bem
	EventFailed    Event = "failed"    // a operação em andamento falhou
	EventRefused   Event = "refused"   // nada foi mexido: dá para tentar de novo
	EventSuspend   Event = "suspend"
	EventResume    Event = "resume"
	EventDelete    Event = "delete"
	EventLost      Event = "lost" // o container foi removido por fora
)

// transitions define a máquina de estados:
//
//	provisioning ─ok→ running ─suspend→ suspending ─ok→ suspended ─resume→ resuming ─ok→ running
//	running | suspended | failed ─delete→ deleting
//	provisioning | suspending | resuming ─falha→ failed
//	resuming ─refused→ suspended
//	running ─lost→ failed
var transitions = map[SandboxState]map[Event]SandboxState{
	StateProvisioning: {EventSucceeded: StateRunning, EventFailed: StateFailed},
	StateRunning:      {EventSuspend: StateSuspending, EventDelete: StateDeleting, EventLost: StateFailed},
	StateSuspending:   {EventSucceeded: StateSuspended, EventFailed: StateFailed},
	StateSuspended:    {EventResume: StateResuming, EventDelete: StateDeleting},
	StateResuming:     {EventSucceeded: StateRunning, EventFailed: StateFailed, EventRefused: StateSuspended},
	StateFailed:       {EventDelete: StateDeleting, EventResume: StateResuming},
	StateDeleting:     {EventFailed: StateFailed},
}

// Transition devolve o próximo estado, ou ErrInvalidTransition.
func Transition(from SandboxState, ev Event) (SandboxState, error) {
	if next, ok := transitions[from][ev]; ok {
		return next, nil
	}
	return "", fmt.Errorf("%w: %s não aceita %s", ErrInvalidTransition, from, ev)
}

// On informa se a sandbox ocupa memória e processador, ou está para ocupar: são
// as que contam em RunningPerUser. A que está suspendendo já cedeu a vaga.
func (s SandboxState) On() bool {
	switch s {
	case StateProvisioning, StateRunning, StateResuming:
		return true
	}
	return false
}

// Busy informa se a sandbox está no meio de uma operação.
func (s SandboxState) Busy() bool {
	switch s {
	case StateProvisioning, StateSuspending, StateResuming, StateDeleting:
		return true
	}
	return false
}

// StaleStateError é a recusa de uma mudança que partia de um estado que já passou.
func StaleStateError(from SandboxState) error {
	return fmt.Errorf("%w: a sandbox não está mais em %s; outra operação chegou antes", ErrConflict, from)
}

// SandboxLimitError é a recusa de criar além do limite da pessoa. É um
// ErrConflict.
type SandboxLimitError struct{ Limit int }

func (e *SandboxLimitError) Error() string {
	return fmt.Sprintf("%s: limite de %d sandboxes por usuário; remova uma antes", ErrConflict, e.Limit)
}

func (e *SandboxLimitError) Unwrap() error { return ErrConflict }
