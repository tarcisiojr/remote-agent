package controlplane

import "time"

// Stats são as contagens da instalação, para as métricas.
type Stats struct {
	Sandboxes map[SandboxState]int
	Tasks     map[TaskGroup]int
	// SchedulerLag é o atraso da tarefa agendada que mais espera; zero se
	// nenhuma venceu.
	SchedulerLag time.Duration
}

// TaskGroup junta as tarefas de um estado vindas da mesma origem.
type TaskGroup struct {
	State string
	// Source é o Provider do gatilho.
	Source string
}
