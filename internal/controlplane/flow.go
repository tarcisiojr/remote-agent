package controlplane

import (
	"context"
	"slices"
	"time"

	"remote-agents/internal/controlplane/scm"
)

// Este arquivo tem os tipos do fluxo pelo quadro: a tarefa anda nas colunas do
// quadro do git, e mover o cartão comanda o agente. A regra é de automation.

// Etapas de uma tarefa acompanhada pelo quadro.
const (
	StageQueue   = "queue"   // a pessoa pôs o cartão aqui: a tarefa começa
	StageWorking = "working" // o agente está trabalhando
	StageWaiting = "waiting" // o agente perguntou e espera a resposta
	StageReview  = "review"  // o MR está aberto
	StageDone    = "done"
	StageFailed  = "failed"
)

// Stages são as etapas, na ordem do trabalho. Só a fila é obrigatória.
var Stages = []string{StageQueue, StageWorking, StageWaiting, StageReview, StageDone, StageFailed}

// Flow liga as etapas às colunas de um quadro.
type Flow struct {
	BoardID   string `json:"boardId"`
	BoardName string `json:"boardName"`
	BoardURL  string `json:"boardUrl"`
	// Stages traz a coluna de cada etapa. Uma etapa ausente não move o cartão, e
	// duas podem ter a mesma coluna.
	Stages map[string]scm.Column `json:"stages"`
	// AnyMover deixa quem pode mover cartões no quadro comandar o agente, mesmo
	// fora de AllowedUsers. Só vale se a organização permitir (BoardMovers).
	AnyMover bool `json:"anyMover"`
}

// StageOf diz qual etapa é a coluna; se várias têm a mesma, a primeira na ordem do
// trabalho. Vazio, a coluna é de fora do fluxo.
func (f Flow) StageOf(column string) string {
	i := slices.IndexFunc(Stages, func(s string) bool {
		c, ok := f.Stages[s]
		return ok && c.ID == column
	})
	if i < 0 {
		return ""
	}
	return Stages[i]
}

// FlowCard é o que a plataforma sabe do cartão de uma issue. O que falta mover
// fica no banco: um reinício não perde nem repete o movimento.
type FlowCard struct {
	TriggerID string
	IssueIID  int
	// Seen é a última coluna em que o cartão foi visto ou posto; vazia, ninguém
	// olhou ainda. Achar o cartão nela não é movimento de ninguém.
	Seen   string
	SeenAt time.Time
	// Closed diz se a issue estava fechada na última vez.
	Closed bool
	// Stage é a etapa da tarefa; vazia, a issue ainda não tem uma.
	Stage string
	// Want é a etapa cuja coluna o cartão ainda precisa alcançar.
	Want    string
	Tries   int // falhas seguidas do servidor
	NextTry time.Time
	// Paused indica que a pessoa levou o cartão para fora do fluxo: a plataforma
	// não o move até ele voltar.
	Paused bool
	// Change indica que a tarefa tem um MR aberto.
	Change bool
	// Disputes conta as vezes seguidas em que o cartão estava onde a plataforma não
	// esperava, à parte das falhas.
	Disputes int
	// Ending indica que a pessoa concluiu a tarefa enquanto a sandbox abria: ela
	// termina assim que der, mesmo depois de um reinício.
	Ending bool
}

// FlowStore guarda o fluxo dos gatilhos e os cartões deles.
type FlowStore interface {
	// SetTriggerFlow troca o fluxo do gatilho e limpa o aviso; nil o desliga. No
	// mesmo quadro, os cartões com tarefa ficam, e o que faltava mover é tentado
	// de novo. seen são os que já estavam na fila e não devem disparar.
	SetTriggerFlow(ctx context.Context, id string, f *Flow, seen []FlowCard) error
	// SetFlowError guarda o que impede o fluxo de andar; vazio, nada impede.
	SetFlowError(ctx context.Context, id, text string) error
	// FlowTriggers traz os gatilhos com fluxo.
	FlowTriggers(ctx context.Context) ([]Trigger, error)
	// FlowCards traz os cartões do gatilho; com issues, só os delas.
	FlowCards(ctx context.Context, triggerID string, issues ...int) ([]FlowCard, error)
	// FlowCard devolve ErrNotFound se a plataforma não conhece o cartão.
	FlowCard(ctx context.Context, triggerID string, iid int) (FlowCard, error)
	// PutFlowCard grava o cartão; ErrNotFound se o gatilho não existe mais.
	PutFlowCard(ctx context.Context, c FlowCard) error
	DeleteFlowCard(ctx context.Context, triggerID string, iid int) error
	// DueFlowCards traz os que falta mover e cuja hora de tentar chegou.
	DueFlowCards(ctx context.Context, now time.Time) ([]FlowCard, error)
}

// BoardMovers diz se a organização e o time deixam um gatilho obedecer a quem
// move cartões sem estar entre quem o aciona.
func (s *Service) BoardMovers(ctx context.Context, teamID string) (bool, error) {
	org, err := s.store.Organization(ctx)
	if err != nil || teamID == "" {
		return err == nil && org.Policy.BoardMovers, err
	}
	teams, err := s.store.ListTeams(ctx)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(teams, func(t Team) bool { return t.ID == teamID })
	if i < 0 { // o time acabou, e o gatilho voltou a ser pessoal
		return org.Policy.BoardMovers, nil
	}
	return org.Policy.Restrict(teams[i].Policy).BoardMovers, nil
}
