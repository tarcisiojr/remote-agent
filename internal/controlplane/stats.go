package controlplane

import "time"

// Stats são as contagens da instalação, para as métricas.
type Stats struct {
	Sandboxes map[SandboxState]int
	Tasks     map[TaskGroup]int
	// SchedulerLag é o atraso da tarefa agendada que mais espera; zero se
	// nenhuma venceu.
	SchedulerLag time.Duration
	// WebhookLag é o mesmo para as entregas dos webhooks, sem contar os destinos
	// que estão falhando: esses esperam por culpa deles.
	WebhookLag time.Duration
	// NetworkIdentity diz se a plataforma reconhece de qual sandbox vem o tráfego.
	NetworkIdentity string
	// NetworkNarrowed diz se os destinos de alguma sandbox dependem de quem ela é.
	NetworkNarrowed bool
	// NetworkRequests é quantos pedidos de destino esperam resposta.
	NetworkRequests int
}

// TaskGroup junta as tarefas de um estado vindas da mesma origem.
type TaskGroup struct {
	State string
	// Source é o Provider do gatilho.
	Source string
}
