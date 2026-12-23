package automation

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/authorship"
)

const maxNote = 2500

// Motivos para um comentário não ir ao agente.
var (
	// ErrAgentNote indica um comentário do próprio agente.
	ErrAgentNote = errors.New("o comentário é do próprio agente")
	// ErrNoteIgnored acompanha os demais motivos.
	ErrNoteIgnored = errors.New("comentário ignorado")
)

// NoteInput é um comentário recebido num MR ou, com IssueIID, numa issue.
type NoteInput struct {
	Project      string
	MRIID        int
	IssueIID     int
	Title        string // da issue, para abrir ou recomeçar a tarefa
	Description  string
	URL          string
	SourceBranch string // vazio se o evento não traz; aí é consultado
	Author       string
	Opener       string // quem escreveu a issue; vazio se o evento não diz
	Outsider     bool   // como em IssueInput
	Body         string
	Location     string    // arquivo e linha comentados, se houver
	At           time.Time // quando foi escrito; zero, agora
}

// mentionPattern aceita marcas como "/agent", "@agente" e "#ia".
var mentionPattern = regexp.MustCompile(`^[@/#!]?[\p{L}\p{N}][\p{L}\p{N}._-]{0,39}$`)

func cleanListen(listen, mention string) (string, string, error) {
	mention = strings.TrimSpace(mention)
	switch listen {
	case "", cp.ListenTask:
		return cp.ListenTask, "", nil
	case cp.ListenAll:
		return cp.ListenAll, "", nil
	case cp.ListenMention:
		if mention == "" {
			mention = AgentCommandPrefix
		}
		if mentionPattern.MatchString(mention) {
			return cp.ListenMention, mention, nil
		}
		return "", "", fmt.Errorf("%w: a marca é uma palavra só, como %s ou @agente", cp.ErrInvalidInput, AgentCommandPrefix)
	}
	return "", "", fmt.Errorf("%w: não sei o que é acionar com %q", cp.ErrInvalidInput, listen)
}

// setListen troca o que aciona o agente.
func setListen(t cp.Trigger, p TriggerPatch) (cp.Trigger, error) {
	if t.IsTool() {
		return cp.Trigger{}, fmt.Errorf("%w: gatilhos de ferramentas recebem todos os eventos", cp.ErrInvalidInput)
	}
	listen, mention := t.Listen, t.Mention
	if p.Listen != nil {
		listen = *p.Listen
	}
	if p.Mention != nil {
		mention = *p.Mention
	}
	var err error
	t.Listen, t.Mention, err = cleanListen(listen, mention)
	return t, err
}

// cutMention tira a marca do começo do comentário.
func cutMention(body, mention string) (string, bool) {
	words := strings.Fields(body)
	if len(words) == 0 || !strings.EqualFold(strings.TrimRight(words[0], ":,"), mention) {
		return body, false
	}
	return strings.TrimSpace(strings.TrimPrefix(body, words[0])), true
}

// NoteText tira do comentário o texto para o agente, conforme o que o gatilho
// escuta. Fora de ListenAll, quem começa citando outra pessoa não fala com ele.
func NoteText(t cp.Trigger, body string) (string, error) {
	body = strings.TrimSpace(body)
	if authorship.ByAgent(body) {
		return "", ErrAgentNote
	}
	mention := t.Mention
	if mention == "" {
		mention = AgentCommandPrefix
	}
	body, marked := cutMention(body, mention)
	if t.Listen == cp.ListenMention && !marked {
		return "", fmt.Errorf("%w: não começa com %s", ErrNoteIgnored, mention)
	}
	if t.Listen != cp.ListenAll && !marked && strings.HasPrefix(body, "@") {
		return "", fmt.Errorf("%w: começa citando outra pessoa", ErrNoteIgnored)
	}
	if body == "" {
		return "", fmt.Errorf("%w: está vazio", ErrNoteIgnored)
	}
	if utf8.RuneCountInString(body) > maxNote {
		body = string([]rune(body)[:maxNote]) + " [comentário truncado; leia o resto na página]"
	}
	return body, nil
}

// HandleNote leva ao agente, em segundo plano, um comentário na issue ou no MR
// da tarefa. Só o dono do gatilho e quem ele liberou comandam o agente.
func (a *Service) HandleNote(ctx context.Context, t cp.Trigger, in NoteInput) error {
	text, err := NoteText(t, in.Body)
	if err != nil {
		return err
	}
	if in.At.After(time.Now()) { // o relógio do servidor de código está adiantado
		in.At = time.Time{}
	}
	account, err := a.authorize(ctx, t, in.Author)
	if err != nil {
		return err
	}
	in.Outsider = !canCommand(account, in.Opener)
	task, err := a.noteTask(ctx, t, account, in)
	newTask := errors.Is(err, cp.ErrNotFound)
	if newTask && (in.IssueIID == 0 || t.Listen != cp.ListenMention && t.Listen != cp.ListenAll) {
		return fmt.Errorf("%w: a conversa não é de uma tarefa deste gatilho", ErrNoteIgnored)
	}
	if err != nil && !newTask {
		return err
	}
	owner, err := a.owner(ctx, t)
	if err != nil {
		return err
	}
	if newTask {
		issue := IssueInput{Project: in.Project, IID: in.IssueIID, Title: in.Title, Description: in.Description, URL: in.URL, Author: in.Author, Outsider: in.Outsider, How: cp.AskedByComment, AskedAt: in.At}
		task, err = a.startIssue(ctx, owner, t, issue, a.notePrompt(t, in, cp.Task{IssueIID: in.IssueIID}, text))
		if !errors.Is(err, cp.ErrConflict) {
			return err
		}
		// Outro evento da mesma issue abriu a tarefa primeiro: o comentário vai para ela.
		if task, err = a.noteTask(ctx, t, account, in); err != nil {
			return err
		}
	}
	if err := a.countNote(ctx, task.ID); err != nil {
		return err
	}
	ask := cp.TaskAsk{By: in.Author, How: cp.AskedByComment, At: in.At}
	if in.IssueIID > 0 { // no MR, o texto é outro
		ask.IssueSum = cp.IssueSum(in.Title, in.Description)
	}
	if err := a.store.SetTaskAsk(ctx, task.ID, ask); err != nil {
		return err
	}
	a.svc.Audit(ctx, owner, "task.instruction", task.ID, in.Author+": "+text)
	// Reabrir a sandbox leva mais do que o servidor espera pela resposta do webhook.
	a.inBackground(func(ctx context.Context) {
		a.answer(ctx, t, task, in, a.deliver(ctx, owner, t, task, in, a.notePrompt(t, in, task, text)))
	})
	return nil
}

// countNote registra uma instrução e devolve ao agente as ações na issue.
// Acima do limite por hora, devolve ErrNoteIgnored.
func (a *Service) countNote(ctx context.Context, taskID string) error {
	limits, err := a.svc.Limits(ctx)
	if err != nil {
		return err
	}
	counted, err := a.store.CountNote(ctx, taskID, time.Now(), limits.NotesPerHour)
	if err == nil && !counted {
		err = fmt.Errorf("%w: limite de %d comentários por hora nesta tarefa", ErrNoteIgnored, limits.NotesPerHour)
	}
	return err
}

// lockTask evita que dois comentários abram duas sandboxes para a mesma tarefa.
func (a *Service) lockTask(id string) (unlock func()) {
	v, _ := a.taskLocks.LoadOrStore(id, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// answer conta, na mesma conversa, o que aconteceu com o comentário.
func (a *Service) answer(ctx context.Context, t cp.Trigger, task cp.Task, in NoteInput, err error) {
	if err != nil {
		a.log.Error("não foi possível entregar o comentário ao agente", "gatilho", t.ID, "erro", err)
	}
	if t.Listen == cp.ListenAll {
		return // nem todo comentário é para o agente: ele fala se tiver o que dizer
	}
	if err != nil && a.toldFailure(ctx, task) {
		return
	}
	reply := "Recebido. O agente está cuidando disso e responde na issue."
	if in.IssueIID == 0 {
		reply = "Recebido. O agente está cuidando disso."
	}
	if now, currentErr := a.currentTask(ctx, task); currentErr == nil && now.State == cp.TaskWaiting {
		if in.IssueIID > 0 && task.BudgetTold == nil && now.BudgetTold != nil {
			return // foi este comentário que a pôs na fila, e tellNoBudget já contou na issue
		}
		reply = "Recebido. A tarefa está na fila, e o agente lê isto quando ela começar."
	}
	if err != nil {
		// O motivo pode ter dados do ambiente, e a issue pode ser pública.
		reply = "Não consegui levar este comentário ao agente. O motivo está no Remote Agents, em Configurações > Automação."
	}
	// Lida de novo: a entrega pode levar minutos, e a conta pode ter perdido o repositório.
	account, err := a.accounts.TriggerAccount(ctx, t)
	if err != nil {
		a.log.Warn("sem conta para responder ao comentário", "gatilho", t.ID, "erro", err)
		return
	}
	comment, number := a.client(t).CommentMergeRequest, in.MRIID
	if in.IssueIID > 0 {
		comment, number = a.client(t).CommentIssue, in.IssueIID
	}
	a.commentFailed(ctx, t, account, comment(ctx, account.BaseURL, account.Token, in.Project, number, a.signed(ctx, t, account, a.noticeMark(ctx, t, task), reply, "")))
}

// toldFailure diz se a falha já foi contada na issue, por stageFailed.
func (a *Service) toldFailure(ctx context.Context, task cp.Task) bool {
	if _, ok := a.flowOf(ctx, task); !ok {
		return false
	}
	now, err := a.currentTask(ctx, task)
	return err == nil && now.State == cp.TaskFailed
}

// signed é o único caminho de um comentário para fora: põe a autoria que a
// política pede e a marca que impede o agente de responder a si mesmo. Com a
// conta de um time, o rodapé não é opcional: no servidor, o autor é o robô. Vale
// a conta que publica (account): a de t pode ter sido trocada depois de lido.
func (a *Service) signed(ctx context.Context, t cp.Trigger, account cp.GitAccount, mark authorship.Mark, text, link string) string {
	policy := a.svc.AuthorshipFor(ctx, t.TeamID)
	if account.TeamID != "" {
		policy.Comment.Value = true
		mark = a.svc.TeamMark(ctx, mark, a.ownerName(ctx, t))
	}
	return policy.Compose(policy.Comment, mark, text, link)
}

// noticeMark é a autoria dos avisos da plataforma sobre uma tarefa: a da sessão
// dela ou, antes de haver uma, a do gatilho.
func (a *Service) noticeMark(ctx context.Context, t cp.Trigger, task cp.Task) authorship.Mark {
	if task.SandboxID != "" && task.Session != "" {
		if sb, err := a.store.GetSandbox(ctx, task.SandboxID); err == nil {
			return a.svc.SessionMark(ctx, sb, task.Session)
		}
	}
	return a.svc.TaskMark(ctx, t, task, a.ownerName(ctx, t))
}

// ownerName é o dono do gatilho, para o nome dele; sem conseguir ler, vazio.
func (a *Service) ownerName(ctx context.Context, t cp.Trigger) cp.User {
	owner, err := a.store.GetUser(ctx, t.OwnerID)
	if err != nil {
		a.log.Warn("sem o nome do dono do gatilho", "gatilho", t.ID, "erro", err)
	}
	return owner
}

// noteTask acha a tarefa pela issue comentada ou pelo branch do MR.
func (a *Service) noteTask(ctx context.Context, t cp.Trigger, account cp.GitAccount, in NoteInput) (cp.Task, error) {
	if in.IssueIID > 0 {
		return a.store.FindTaskByIssue(ctx, t.ID, in.IssueIID)
	}
	branch := in.SourceBranch
	if branch == "" {
		var err error
		if branch, err = a.client(t).MergeRequestBranch(ctx, account.BaseURL, account.Token, in.Project, in.MRIID); err != nil {
			return cp.Task{}, fmt.Errorf("lendo o branch do MR: %w", err)
		}
	}
	return a.store.FindTaskByBranch(ctx, t.ID, branch)
}

// typing é como uma mensagem chega a uma sessão viva. ready, se houver, devolve *heldError
// se ela deve esperar.
type typing struct {
	ready func(ctx context.Context, task cp.Task) error
	send  func(ctx context.Context, sandboxID, session, text string) error
}

// deliver digita a mensagem na sessão da tarefa. Se ela terminou, reabre a
// mesma, com a mesma conversa; se a sandbox foi apagada, recomeça em outra.
func (a *Service) deliver(ctx context.Context, owner cp.User, t cp.Trigger, task cp.Task, in NoteInput, prompt string) error {
	return a.deliverBy(ctx, owner, t, task, in, prompt, typing{send: a.sessions.SendInput})
}

// deliverBy é deliver com outro jeito de digitar.
func (a *Service) deliverBy(ctx context.Context, owner cp.User, t cp.Trigger, task cp.Task, in NoteInput, prompt string, by typing) error {
	defer a.lockTask(task.ID)()
	// A tarefa pode ter mudado de sessão enquanto esperava a vez.
	task, err := a.currentTask(ctx, task)
	if err != nil {
		return err
	}
	if task.State == cp.TaskWaiting {
		kept, err := a.store.AddPending(ctx, task.ID, prompt) // vai junto quando ela começar
		if err != nil || kept {
			return err
		}
		// Saiu da fila neste instante: o comentário é um pedido novo.
		if task, err = a.currentTask(ctx, task); err != nil {
			return err
		}
	}
	if by.ready != nil {
		if err := by.ready(ctx, task); err != nil {
			return err
		}
		task.How = cp.AskedToGoOn // ninguém pediu: é um aviso da plataforma
	}
	if task.Session != "" {
		send := func() error {
			return by.send(ctx, task.SandboxID, task.Session, strings.Join(strings.Fields(prompt), " "))
		}
		if by.ready != nil { // pode ser recusada, e o cartão não anda
			err = a.sendWorking(ctx, task, send)
		} else {
			a.setStage(ctx, task, cp.StageWorking) // antes: o agente pode responder em seguida
			err = send()
		}
		if err == nil {
			if task.State == cp.TaskRunning {
				return nil
			}
			return a.store.UpdateTask(ctx, task.ID, "", "", cp.TaskRunning, "")
		}
		var held *heldError
		if errors.As(err, &held) {
			return err
		}
		a.log.Info("sessão da tarefa indisponível; reabrindo", "tarefa", task.ID, "erro", err)
	}
	gone, err := a.sandboxGone(ctx, task)
	if err != nil {
		return a.fail(ctx, task, "", err)
	}
	session := sessionName(task)
	if gone {
		issue := IssueInput{Project: task.Project, IID: task.IssueIID, Title: task.Title, Description: in.Description, URL: task.IssueURL, Outsider: in.Outsider, Partial: true}
		return a.run(ctx, owner, t, task, session, RestartPrompt(t, task, issue, prompt))
	}
	if err := a.reopen(ctx, owner, t, task, session, prompt); err != nil && !a.waits(ctx, task, prompt, err) {
		return a.fail(ctx, task, "", err)
	}
	return nil
}

// sessionName é sempre o mesmo para a tarefa: uma conversa, uma sessão.
func sessionName(task cp.Task) string {
	if task.Session != "" {
		return task.Session
	}
	if task.IssueIID > 0 {
		return fmt.Sprintf("issue-%d", task.IssueIID)
	}
	return strings.TrimPrefix(task.Branch, "agent/")
}

func (a *Service) currentTask(ctx context.Context, task cp.Task) (cp.Task, error) {
	if task.IssueIID > 0 {
		return a.store.FindTaskByIssue(ctx, task.TriggerID, task.IssueIID)
	}
	return a.store.FindTaskByBranch(ctx, task.TriggerID, task.Branch)
}

// sandboxGone informa se a sandbox da tarefa foi apagada ou nem chegou a existir.
func (a *Service) sandboxGone(ctx context.Context, task cp.Task) (bool, error) {
	if task.SandboxID == "" {
		return true, nil
	}
	sb, err := a.store.GetSandbox(ctx, task.SandboxID)
	if errors.Is(err, cp.ErrNotFound) {
		return true, nil
	}
	return err == nil && sb.State == cp.StateDeleting, err
}

// reopen continua a conversa da tarefa numa sessão nova da mesma sandbox.
func (a *Service) reopen(ctx context.Context, owner cp.User, t cp.Trigger, task cp.Task, session, prompt string) error {
	sb, err := a.store.GetSandbox(ctx, task.SandboxID)
	if err != nil {
		return err
	}
	if sb.State == cp.StateSuspended || sb.State == cp.StateFailed {
		if cp.VolumeInDoubt(sb) {
			return fmt.Errorf("%w: a sandbox espera uma pessoa conferir o workspace e retomá-la: %s", cp.ErrConflict, sb.LastError)
		}
		// Uma pessoa retoma mesmo sem verba, para salvar o que fez; a automação espera.
		if err := a.svc.CheckTeamBudget(ctx, sb.TeamID); err != nil {
			return err
		}
		if _, err := a.svc.Resume(ctx, owner, sb.ID); err != nil {
			return err
		}
	}
	if err := a.waitReady(ctx, sb.ID); err != nil {
		return err
	}
	cmd, err := a.taskCommand(ctx, t, task, sb, true, prompt)
	if err != nil {
		return err
	}
	a.setStage(ctx, task, cp.StageWorking)
	if _, err := a.svc.OpenSession(ctx, a.sessions, sb, cp.SessionRequest{Name: session, Launch: cmd, Mark: a.svc.TaskMark(ctx, t, task, owner)}); err != nil {
		// Retomar a sandbox pode ter trazido a sessão de volta, e a entrega pode ter
		// falhado só por um instante: o nome repetido impede uma segunda.
		if a.settle(ctx); a.sessions.SendInput(ctx, sb.ID, session, strings.Join(strings.Fields(prompt), " ")) != nil {
			return err
		}
	}
	return a.store.UpdateTask(ctx, task.ID, "", session, cp.TaskRunning, "")
}

// settle espera o agente de uma sessão recém-aberta começar a ler o teclado.
func (a *Service) settle(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(a.SettleTime):
	}
}

// restart recomeça a tarefa que falhou ou perdeu a sandbox, quando a label é
// posta de novo. A que ainda tem sandbox continua por comentários.
func (a *Service) restart(ctx context.Context, owner cp.User, t cp.Trigger, task cp.Task, in IssueInput) (cp.Task, error) {
	gone, err := a.sandboxGone(ctx, task)
	if err != nil {
		return cp.Task{}, err
	}
	if !gone || task.State == cp.TaskWaiting {
		return cp.Task{}, fmt.Errorf("%w: a issue #%d já tem uma tarefa", cp.ErrConflict, in.IID)
	}
	if err := a.store.SetTaskAsk(ctx, task.ID, cp.TaskAsk{By: in.Author, How: in.How, IssueSum: cp.IssueSum(in.Title, in.Description)}); err != nil {
		return cp.Task{}, err
	}
	if err := a.store.UpdateTask(ctx, task.ID, "", "", cp.TaskStarting, ""); err != nil {
		return cp.Task{}, err
	}
	a.svc.Audit(ctx, owner, "task.start", task.ID, fmt.Sprintf("%s#%d por %s, de novo", in.Project, in.IID, in.Author))
	task.State, task.Detail, task.How = cp.TaskStarting, "", in.How
	a.launch(owner, t, task, fmt.Sprintf("issue-%d", in.IID), RestartPrompt(t, task, in, ""))
	return task, nil
}
