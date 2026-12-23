package automation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// Este arquivo configura o fluxo pelo quadro: qual quadro acompanhar, que coluna
// é cada etapa, e o que impede isso de funcionar.

// stageNames são as etapas como a pessoa as vê.
var stageNames = map[string]string{
	cp.StageQueue: "Fila", cp.StageWorking: "Trabalhando", cp.StageWaiting: "Esperando resposta",
	cp.StageReview: "Em revisão", cp.StageDone: "Concluída", cp.StageFailed: "Falhou",
}

// usualColumns são nomes comuns de coluna para cada etapa, do mais ao menos
// provável, em minúsculas.
var usualColumns = map[string][]string{
	cp.StageQueue:   {"fila", "pronto para o agente", "ready", "to do", "todo", "a fazer"},
	cp.StageWorking: {"trabalhando", "em andamento", "fazendo", "in progress", "doing", "wip"},
	cp.StageWaiting: {"esperando resposta", "aguardando", "aguardando resposta", "bloqueado", "waiting", "blocked", "on hold"},
	cp.StageReview:  {"em revisão", "revisão", "in review", "review", "code review"},
	cp.StageDone:    {"concluída", "concluído", "feito", "pronto", "done", "closed"},
	cp.StageFailed:  {"falhou", "failed"},
}

// suggest liga as etapas às colunas de nome conhecido.
func suggest(b scm.Board) map[string]string {
	out := map[string]string{}
	for stage, names := range usualColumns {
		for _, name := range names {
			if i := slices.IndexFunc(b.Columns, func(c scm.Column) bool { return scm.SameColumn(c.Name, name) }); i >= 0 {
				out[stage] = b.Columns[i].ID
				break
			}
		}
	}
	return out
}

// BoardChoice é um quadro que o gatilho pode acompanhar.
type BoardChoice struct {
	scm.Board
	// Suggested traz, por etapa, o ID da coluna de nome parecido.
	Suggested map[string]string `json:"suggested"`
}

// FlowRequest é o fluxo que a pessoa quer.
type FlowRequest struct {
	BoardID string `json:"boardId"`
	// Stages traz o ID da coluna de cada etapa. Só a fila (queue) é obrigatória.
	Stages map[string]string `json:"stages"`
	// AnyMover deixa quem pode mover cartões no quadro comandar o agente.
	AnyMover bool `json:"anyMover"`
	// StartQueued começa também as tarefas dos cartões que já estão na fila.
	StartQueued bool `json:"startQueued"`
}

// FlowCheck é o que se sabe antes de ligar o fluxo.
type FlowCheck struct {
	// Problems é o que impede de ligar; vazio, pode.
	Problems []string `json:"problems"`
	// Warnings não impede, mas a pessoa precisa saber.
	Warnings []string `json:"warnings"`
	// Queued é quantos cartões já estão na fila.
	Queued int `json:"queued"`
	// Polled indica que o servidor não avisa das mudanças, e a plataforma consulta
	// o quadro cerca de uma vez por minuto.
	Polled bool `json:"polled"`
	// MoversAllowed diz se a organização e o time aceitam AnyMover.
	MoversAllowed bool `json:"moversAllowed"`
}

// boardAccess é a conta e o servidor com que um gatilho usa os quadros. Quem o
// configura é só o dono: os quadros são lidos com a conta dele ou, se ele também
// tem uma pessoal no servidor, com a do time.
type boardAccess struct {
	trigger  cp.Trigger
	provider scm.Provider
	account  cp.GitAccount
	project  string
}

// errOwnerStopped indica que quem é dono do gatilho não usa mais agentes: a conta
// dele não lê nem move o quadro.
var errOwnerStopped = errors.New("quem é dono do gatilho não pode mais usar agentes")

func (a *Service) boardAccess(ctx context.Context, t cp.Trigger) (boardAccess, error) {
	if _, err := a.owner(ctx, t); errors.Is(err, cp.ErrForbidden) {
		return boardAccess{}, fmt.Errorf("%w: %w", errOwnerStopped, err)
	} else if err != nil {
		return boardAccess{}, err
	}
	if err := a.accounts.CheckRepo(ctx, t.RepoUse()); err != nil {
		return boardAccess{}, err
	}
	account, err := a.accounts.TriggerAccount(ctx, t)
	if err != nil {
		return boardAccess{}, err
	}
	if err := cp.CheckBoardOwner(account); err != nil {
		return boardAccess{}, err
	}
	project, err := scm.ProjectPath(t.RepoURL, account.BaseURL)
	if err != nil {
		return boardAccess{}, fmt.Errorf("%w: %w", cp.ErrInvalidInput, err)
	}
	p, _ := a.scm.ByID(t.Provider)
	return boardAccess{t, p, account, project}, nil
}

// ownBoards confere que a pessoa pode configurar o fluxo do gatilho.
func (a *Service) ownBoards(ctx context.Context, user cp.User, id string) (boardAccess, error) {
	t, err := a.trigger(ctx, user, cp.LendTrigger, id)
	if err != nil {
		return boardAccess{}, err
	}
	if t.IsTool() || t.IsSchedule() {
		return boardAccess{}, fmt.Errorf("%w: só um gatilho de repositório acompanha um quadro", cp.ErrInvalidInput)
	}
	if err := a.checkToken(ctx, user, t); err != nil {
		return boardAccess{}, err
	}
	return a.boardAccess(ctx, t)
}

func (b boardAccess) boards(ctx context.Context) ([]scm.Board, error) {
	return b.provider.Client.Boards(ctx, b.account.BaseURL, b.account.Token, b.project)
}

func (b boardAccess) board(ctx context.Context, id string) (scm.Board, error) {
	return b.provider.Client.Board(ctx, b.account.BaseURL, b.account.Token, b.project, id)
}

func (b boardAccess) cards(ctx context.Context, board, column string) ([]scm.Card, error) {
	return b.provider.Client.Cards(ctx, b.account.BaseURL, b.account.Token, b.project, board, column)
}

func (b boardAccess) card(ctx context.Context, iid int) (scm.Card, error) {
	return b.provider.Client.Card(ctx, b.account.BaseURL, b.account.Token, b.project, b.trigger.Flow.BoardID, iid)
}

func (b boardAccess) place(ctx context.Context, iid int, column string, reopen bool) (scm.Card, error) {
	return b.provider.Client.PlaceCard(ctx, b.account.BaseURL, b.account.Token, b.project, b.trigger.Flow.BoardID, iid, column, reopen)
}

func (b boardAccess) mover(ctx context.Context, iid int, column scm.Column, closed bool) (scm.Mover, error) {
	return b.provider.Client.CardMover(ctx, b.account.BaseURL, b.account.Token, b.project, b.trigger.Flow.BoardID, iid, column, closed)
}

// issue lê a issue de um cartão.
func (b boardAccess) issue(ctx context.Context, iid int) (scm.Issue, error) {
	return b.provider.Client.GetIssue(ctx, b.account.BaseURL, b.account.Token, b.project, iid)
}

// FlowBoards lista os quadros que o gatilho pode acompanhar.
func (a *Service) FlowBoards(ctx context.Context, user cp.User, id string) ([]BoardChoice, error) {
	access, err := a.ownBoards(ctx, user, id)
	if err != nil {
		return nil, err
	}
	boards, err := access.boards(ctx)
	if err != nil {
		return nil, a.boardProblem(access.trigger, err)
	}
	out := make([]BoardChoice, 0, len(boards))
	for _, b := range boards {
		out = append(out, BoardChoice{b, suggest(b)})
	}
	return out, nil
}

// boardProblem explica a quem configura por que o servidor recusou.
func (a *Service) boardProblem(t cp.Trigger, err error) error {
	a.log.Warn("não foi possível usar o quadro", "gatilho", t.ID, "erro", err)
	return fmt.Errorf("%w: %s", cp.ErrConflict, flowProblem(err, scm.Column{}))
}

// flowProblem diz o que impede o fluxo de andar e o que fazer. O detalhe do
// servidor fica no registro: o texto aparece para o time.
func flowProblem(err error, column scm.Column) string {
	var missing *scm.ColumnError
	var account *cp.AccountMissingError
	var denied *cp.RepoDeniedError
	switch {
	case errors.Is(err, errOwnerStopped):
		return errOwnerStopped.Error() + "; o cartão volta a andar se o acesso voltar"
	case errors.Is(err, scm.ErrMoverUnsure):
		return scm.ErrMoverUnsure.Error() + "; mova-o de novo"
	case errors.As(err, &account):
		return account.Error()
	case errors.As(err, &denied):
		return denied.Error()
	case errors.Is(err, scm.ErrNoCard):
		return "a issue não está no quadro; adicione-a para acompanhar o andamento"
	case errors.As(err, &missing):
		return fmt.Sprintf("a coluna %q não existe mais no quadro; escolha outra em Acompanhar pelo quadro", column.Name)
	case errors.Is(err, scm.ErrBoardGone):
		return scm.ErrBoardGone.Error() + "; escolha outro ou confira o acesso da conta"
	case errors.Is(err, scm.ErrBoardUnlinked):
		return scm.ErrBoardUnlinked.Error() + "; ligue-o ao repositório na página do projeto ou escolha outro. A conta do time pelo GitHub App só usa os ligados"
	case errors.Is(err, scm.ErrBoardTooBig):
		return scm.ErrBoardTooBig.Error()
	case errors.Is(err, scm.ErrRateLimited):
		return "o servidor de código atingiu o limite de uso da conta; a plataforma tenta de novo daqui a pouco"
	case errors.Is(err, scm.ErrUnauthorized):
		return "a conta de código não alcança o quadro. Conectada por token, inclua nele " + needBoards + " e troque-o em Configurações ou, se a conta é do time, em Times. Conectada sem token, confira a permissão Projects do GitHub App, que não alcança quadros de conta pessoal, ou o acesso da pessoa ao projeto no GitLab"
	}
	return "o servidor de código não respondeu como esperado; a plataforma tenta de novo daqui a pouco"
}

// buildFlow confere o pedido contra o quadro de agora.
func (a *Service) buildFlow(ctx context.Context, access boardAccess, req FlowRequest) (cp.Flow, error) {
	if req.BoardID == "" || len(req.BoardID) > 200 {
		return cp.Flow{}, fmt.Errorf("%w: escolha o quadro", cp.ErrInvalidInput)
	}
	b, err := access.board(ctx, req.BoardID)
	if err != nil {
		return cp.Flow{}, a.boardProblem(access.trigger, err)
	}
	f := cp.Flow{BoardID: b.ID, BoardName: b.Name, BoardURL: b.URL, Stages: map[string]scm.Column{}, AnyMover: req.AnyMover}
	for stage, id := range req.Stages {
		if !slices.Contains(cp.Stages, stage) {
			return cp.Flow{}, fmt.Errorf("%w: a etapa %q não existe", cp.ErrInvalidInput, stage)
		}
		if id == "" {
			continue
		}
		column, ok := b.Column(id)
		if !ok {
			return cp.Flow{}, fmt.Errorf("%w: a coluna da etapa %s não existe no quadro", cp.ErrInvalidInput, stageNames[stage])
		}
		f.Stages[stage] = column
	}
	queue, ok := f.Stages[cp.StageQueue]
	if !ok {
		return cp.Flow{}, fmt.Errorf("%w: escolha a coluna da fila, a que faz o agente começar", cp.ErrInvalidInput)
	}
	for _, end := range []string{cp.StageDone, cp.StageFailed} {
		if c, ok := f.Stages[end]; ok && (c == queue || c == f.Stages[cp.StageWorking]) {
			return cp.Flow{}, fmt.Errorf("%w: %s precisa de uma coluna diferente da fila e de Trabalhando", cp.ErrInvalidInput, stageNames[end])
		}
	}
	return f, nil
}

// CheckFlow diz o que aconteceria ao ligar o fluxo, sem ligá-lo.
func (a *Service) CheckFlow(ctx context.Context, user cp.User, id string, req FlowRequest) (FlowCheck, error) {
	access, err := a.ownBoards(ctx, user, id)
	if err != nil {
		return FlowCheck{}, err
	}
	out := FlowCheck{Problems: []string{}, Warnings: []string{}, Polled: access.provider.PollBoards}
	if out.MoversAllowed, err = a.svc.BoardMovers(ctx, access.trigger.TeamID); err != nil {
		return FlowCheck{}, err
	}
	if req.AnyMover && !out.MoversAllowed {
		out.Problems = append(out.Problems, moversRefused)
	}
	f, err := a.buildFlow(ctx, access, req)
	if errors.Is(err, cp.ErrInvalidInput) || errors.Is(err, cp.ErrConflict) {
		out.Problems = append(out.Problems, reason(err))
		return out, nil
	}
	if err != nil {
		return FlowCheck{}, err
	}
	cards, err := access.cards(ctx, f.BoardID, f.Stages[cp.StageQueue].ID)
	if err != nil {
		out.Problems = append(out.Problems, flowProblem(err, f.Stages[cp.StageQueue]))
	}
	out.Queued = len(open(cards))
	report, err := access.provider.Client.Permissions(ctx, access.account.BaseURL, access.account.Token, []string{access.project})
	if err != nil {
		a.log.WarnContext(ctx, "não foi possível conferir as permissões do token", "gatilho", id, "erro", err)
		out.Warnings = append(out.Warnings, "Não foi possível conferir se o token move cartões. Se ele não puder, o aviso aparece aqui no gatilho.")
	}
	for _, p := range report.Permissions {
		if p.Key != scm.KeyBoards {
			continue
		}
		switch p.State {
		case scm.PermissionMissing:
			out.Problems = append(out.Problems, "O token da conta não move cartões. "+p.Detail)
		case scm.PermissionUnknown:
			out.Warnings = append(out.Warnings, "Não dá para saber, sem mover um cartão, se o token permite isso. "+p.Detail)
		}
	}
	return out, nil
}

// reason tira do erro o texto que classifica a recusa.
func reason(err error) string {
	text := err.Error()
	for _, kind := range []error{cp.ErrInvalidInput, cp.ErrConflict} {
		text = strings.TrimPrefix(text, kind.Error()+": ")
	}
	return text
}

const moversRefused = "a organização ou o time não deixa quem só move cartões comandar o agente"

func open(cards []scm.Card) []scm.Card {
	return slices.DeleteFunc(cards, func(c scm.Card) bool { return c.Closed })
}

// SetFlow liga ou muda o fluxo do gatilho. Os cartões que já estão na fila só
// começam se a pessoa pedir: ela pode ter apontado para uma coluna cheia.
func (a *Service) SetFlow(ctx context.Context, user cp.User, id string, req FlowRequest) (cp.Trigger, error) {
	access, err := a.ownBoards(ctx, user, id)
	if err != nil {
		return cp.Trigger{}, err
	}
	if req.AnyMover {
		if ok, err := a.svc.BoardMovers(ctx, access.trigger.TeamID); err != nil || !ok {
			return cp.Trigger{}, errors.Join(err, fmt.Errorf("%w: %s", cp.ErrInvalidInput, moversRefused))
		}
	}
	f, err := a.buildFlow(ctx, access, req)
	if err != nil {
		return cp.Trigger{}, err
	}
	queue := f.Stages[cp.StageQueue].ID
	cards, err := access.cards(ctx, f.BoardID, queue)
	if err != nil {
		return cp.Trigger{}, a.boardProblem(access.trigger, err)
	}
	cards = open(cards)
	now := time.Now()
	seen := make([]cp.FlowCard, 0, len(cards))
	for _, c := range cards {
		seen = append(seen, cp.FlowCard{IssueIID: c.IID, Seen: queue, SeenAt: now, NextTry: now})
	}
	if err := a.store.SetTriggerFlow(ctx, id, &f, seen); err != nil {
		return cp.Trigger{}, err
	}
	a.svc.Audit(ctx, user, "trigger.flow", id, describeFlow(f, req.StartQueued, len(cards)))
	a.boardTurns.Delete(id)
	t, err := a.store.GetTrigger(ctx, id)
	if err == nil && req.StartQueued && len(cards) > 0 {
		access.trigger = t
		a.inBackground(func(ctx context.Context) { a.startQueued(ctx, access, cards) })
	}
	return t, err
}

func describeFlow(f cp.Flow, start bool, queued int) string {
	parts := []string{f.BoardName}
	for _, stage := range cp.Stages {
		if c, ok := f.Stages[stage]; ok {
			parts = append(parts, stage+"="+c.Name)
		}
	}
	text := strings.Join(parts, ", ")
	if f.AnyMover {
		text += ", quem move cartões comanda"
	}
	if start {
		text += fmt.Sprintf(", começando %d da fila", queued)
	}
	return text
}

// ClearFlow desliga o fluxo. As tarefas seguem, sem o cartão andar.
func (a *Service) ClearFlow(ctx context.Context, user cp.User, id string) (cp.Trigger, error) {
	t, err := a.trigger(ctx, user, cp.LendTrigger, id)
	if err != nil {
		return cp.Trigger{}, err
	}
	if err := a.checkToken(ctx, user, t); err != nil {
		return cp.Trigger{}, err
	}
	if err := a.store.SetTriggerFlow(ctx, id, nil, nil); err != nil {
		return cp.Trigger{}, err
	}
	a.svc.Audit(ctx, user, "trigger.flow", id, "desligado")
	t.Flow, t.FlowError = nil, ""
	return t, nil
}

// TaskBoard é onde a tarefa está no quadro.
type TaskBoard struct {
	Stage  string `json:"stage"`
	Column string `json:"column,omitempty"` // da etapa; vazia, ela não move o cartão
	Board  string `json:"board"`
	URL    string `json:"url"`
	// Paused indica que alguém levou o cartão para fora do fluxo.
	Paused bool `json:"paused,omitempty"`
}

// TaskBoards diz, na ordem de tasks, onde cada uma está; nil, a tarefa não é
// acompanhada por um quadro.
func (a *Service) TaskBoards(ctx context.Context, tasks []cp.Task) ([]*TaskBoard, error) {
	triggers, err := a.store.FlowTriggers(ctx)
	if err != nil {
		return nil, err
	}
	issues := map[string][]int{}
	for _, k := range tasks {
		issues[k.TriggerID] = append(issues[k.TriggerID], k.IssueIID)
	}
	known := map[string]map[int]*TaskBoard{}
	for _, t := range triggers {
		if len(issues[t.ID]) == 0 {
			continue
		}
		cards, err := a.store.FlowCards(ctx, t.ID, issues[t.ID]...)
		if err != nil {
			return nil, err
		}
		known[t.ID] = map[int]*TaskBoard{}
		for _, c := range cards {
			if c.Stage != "" {
				known[t.ID][c.IssueIID] = &TaskBoard{Stage: c.Stage, Column: t.Flow.Stages[c.Stage].Name, Board: t.Flow.BoardName, URL: t.Flow.BoardURL, Paused: c.Paused}
			}
		}
	}
	out := make([]*TaskBoard, len(tasks))
	for i, k := range tasks {
		out[i] = known[k.TriggerID][k.IssueIID]
	}
	return out, nil
}
