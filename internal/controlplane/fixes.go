package controlplane

import (
	"context"
	"time"

	"remote-agents/internal/controlplane/scm"
)

// Este arquivo tem os tipos da correção do CI: a plataforma acompanha o MR ou PR que uma
// tarefa abriu por ela e leva ao agente a falha do último commit. A regra é de
// automation. Ver ADR 0040.

// Tentativas por MR que um gatilho escolhe.
const (
	MaxFixAttempts     = 5
	DefaultFixAttempts = 2
)

// TriggerFix liga a correção do CI num gatilho de repositório.
type TriggerFix struct {
	// Attempts é quantas vezes o agente tenta em cada MR ou PR.
	Attempts int `json:"attempts"`
}

// Estados de um MR ou PR acompanhado.
const (
	FixWatching = "watching" // espera o CI ou a hora de avisar o agente
	FixSending  = "sending"  // a tentativa foi contada, e o aviso está a caminho
	FixWorking  = "working"  // o agente recebeu a falha
	FixStopped  = "stopped"  // parou, e uma pessoa foi avisada; não volta
	FixDone     = "done"     // a mudança fechou, ou deixou de ser a da tarefa
)

// ChangeFix é o acompanhamento do CI de um MR ou PR que a plataforma abriu numa tarefa.
type ChangeFix struct {
	ID     string
	TaskID string
	IID    int
	Branch string
	State  string
	// Attempts são as tentativas já gastas. Nunca diminui, a não ser que o aviso não tenha
	// chegado ao agente.
	Attempts int
	// CheckAt é quando olhar o CI de novo; nil, só um evento o faz olhar.
	CheckAt              *time.Time
	CreatedAt, UpdatedAt time.Time
	// Version muda a cada gravação; ver FixStore.PutFix.
	Version int
	FixData
}

// FixMark identifica uma falha que o agente recebeu.
type FixMark struct {
	// Handled é o commit dela, e Failure, a impressão; vazia, não há com o que comparar.
	Handled string `json:"handled,omitempty"`
	Failure string `json:"failure,omitempty"`
	// Pipeline é a definição do pipeline em Handled.
	Pipeline string `json:"pipeline,omitempty"`
	// Given são os jobs dela, que o agente lê mesmo com uma falha nova à espera.
	Given []scm.FailedJob `json:"given,omitempty"`
	// Doubt diz que um reinício pegou o aviso a caminho: a falha vai de novo, mas o agente
	// pode já ter agido por ela.
	Doubt bool `json:"doubt,omitempty"`
}

// FixData é a parte que o banco não consulta.
type FixData struct {
	URL string `json:"url,omitempty"`
	// Head é o último commit visto, desde HeadAt.
	Head   string    `json:"head,omitempty"`
	HeadAt time.Time `json:"headAt,omitzero"`
	// FixMark é a última falha que o agente recebeu. Undo é a anterior, enquanto o aviso não
	// chega.
	FixMark
	Undo *FixMark `json:"undo,omitempty"`
	// Compared é o último commit cuja definição do pipeline foi comparada.
	Compared string `json:"compared,omitempty"`
	// Signed é a última falha cujos logs foram lidos, e Sign, a impressão dela.
	Signed string `json:"signed,omitempty"`
	Sign   string `json:"sign,omitempty"`
	// Limit é quantas tentativas havia na última.
	Limit int `json:"limit,omitempty"`
	// Detail explica o estado a quem o vê na tela.
	Detail string `json:"detail,omitempty"`
	// Jobs são os que falharam na última falha vista.
	Jobs []scm.FailedJob `json:"jobs,omitempty"`
	// Waits é o motivo da espera por lugar (ReasonTeamBudget e os outros), desde WaitSince;
	// vazio, a falha não espera por isso.
	Waits     string    `json:"waits,omitempty"`
	WaitSince time.Time `json:"waitSince,omitzero"`
	// Tries conta as falhas seguidas ao avisar no MR que parou.
	Tries int `json:"tries,omitempty"`
}

// Open diz se o CI ainda é acompanhado.
func (f ChangeFix) Open() bool { return f.State != FixStopped && f.State != FixDone }

// WaitFor registra o motivo da espera por lugar; vazio, ela acabou.
func (f *FixData) WaitFor(reason string, now time.Time) { waitFor(&f.Waits, &f.WaitSince, reason, now) }

// HeldFix é uma correção que espera lugar, com o que a lista da fila mostra da tarefa dela.
type HeldFix struct {
	ChangeFix
	TriggerID, Title string
}

// FixStore guarda a correção do CI dos gatilhos e o que ela acompanha.
type FixStore interface {
	// SetTriggerFix liga, muda ou, com nil, desliga a correção.
	SetTriggerFix(ctx context.Context, id string, f *TriggerFix) error
	// PutFix grava e devolve a versão nova. Com Version zero, é um MR novo. Devolve
	// ErrConflict se a tarefa já tem esse MR, ou se ele mudou desde que foi lido, e
	// ErrNotFound se ele ou a tarefa não existe mais.
	PutFix(ctx context.Context, f ChangeFix) (int, error)
	GetFix(ctx context.Context, id string) (ChangeFix, error)
	// DueFixes traz os que passaram da hora de olhar, do mais atrasado para o menos.
	DueFixes(ctx context.Context, now time.Time, limit int) ([]ChangeFix, error)
	// WakeFixes adianta para at a hora dos que estão abertos no branch, nas tarefas do
	// gatilho, e diz quantos são.
	WakeFixes(ctx context.Context, triggerID, branch string, at time.Time) (int, error)
	// HeldFixes traz os que esperam lugar para levar a falha ao agente.
	HeldFixes(ctx context.Context) ([]HeldFix, error)
	// SendingFixes traz os que ficaram com o aviso a caminho.
	SendingFixes(ctx context.Context) ([]ChangeFix, error)
	// TaskFixes traz os das tarefas, do mais novo para o mais antigo.
	TaskFixes(ctx context.Context, taskIDs []string) ([]ChangeFix, error)
}
