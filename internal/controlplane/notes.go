package controlplane

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"remote-agents/internal/controlplane/scm"
)

const (
	// agentMark não aparece na página. Os comentários do agente saem com a conta
	// do dono: sem a marca, o agente responderia a si mesmo.
	agentMark = "<!-- remote-agents -->"
	maxNote   = 2500
)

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
	Location     string // arquivo e linha comentados, se houver
}

// mentionPattern aceita marcas como "/agent", "@agente" e "#ia".
var mentionPattern = regexp.MustCompile(`^[@/#!]?[\p{L}\p{N}][\p{L}\p{N}._-]{0,39}$`)

func cleanListen(listen, mention string) (string, string, error) {
	mention = strings.TrimSpace(mention)
	switch listen {
	case "", ListenTask:
		return ListenTask, "", nil
	case ListenAll:
		return ListenAll, "", nil
	case ListenMention:
		if mention == "" {
			mention = AgentCommandPrefix
		}
		if mentionPattern.MatchString(mention) {
			return ListenMention, mention, nil
		}
		return "", "", fmt.Errorf("%w: a marca é uma palavra só, como %s ou @agente", ErrInvalidInput, AgentCommandPrefix)
	}
	return "", "", fmt.Errorf("%w: não sei o que é acionar com %q", ErrInvalidInput, listen)
}

// SetTriggerListen troca o que aciona o agente. Só o dono pode.
func (a *Automation) SetTriggerListen(ctx context.Context, user User, id, listen, mention string) (Trigger, error) {
	t, err := a.ownTrigger(ctx, user, id)
	if err != nil {
		return Trigger{}, err
	}
	if t.IsTool() {
		return Trigger{}, fmt.Errorf("%w: gatilhos de ferramentas recebem todos os eventos", ErrInvalidInput)
	}
	if t.Listen, t.Mention, err = cleanListen(listen, mention); err != nil {
		return Trigger{}, err
	}
	if err := a.store.SetTriggerListen(ctx, id, t.Listen, t.Mention); err != nil {
		return Trigger{}, err
	}
	a.svc.Audit(ctx, user, "trigger.listen", id, strings.TrimSpace(t.Listen+" "+t.Mention))
	return t, nil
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
func NoteText(t Trigger, body string) (string, error) {
	body = strings.TrimSpace(body)
	if strings.HasSuffix(body, agentMark) {
		return "", ErrAgentNote
	}
	mention := t.Mention
	if mention == "" {
		mention = AgentCommandPrefix
	}
	body, marked := cutMention(body, mention)
	if t.Listen == ListenMention && !marked {
		return "", fmt.Errorf("%w: não começa com %s", ErrNoteIgnored, mention)
	}
	if t.Listen != ListenAll && !marked && strings.HasPrefix(body, "@") {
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
func (a *Automation) HandleNote(ctx context.Context, t Trigger, in NoteInput) error {
	text, err := NoteText(t, in.Body)
	if err != nil {
		return err
	}
	cred, err := a.authorize(ctx, t, in.Author)
	if err != nil {
		return err
	}
	_, trusted, err := a.commands(ctx, t, in.Opener)
	if err != nil {
		return err
	}
	in.Outsider = !trusted
	task, err := a.noteTask(ctx, t, cred, in)
	newTask := errors.Is(err, ErrNotFound)
	if newTask && (in.IssueIID == 0 || t.Listen != ListenMention && t.Listen != ListenAll) {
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
		issue := IssueInput{Project: in.Project, IID: in.IssueIID, Title: in.Title, Description: in.Description, URL: in.URL, Author: in.Author, Outsider: in.Outsider}
		task, err = a.startIssue(ctx, owner, t, issue, notePrompt(t, in, Task{IssueIID: in.IssueIID}, text))
		if !errors.Is(err, ErrConflict) {
			return err
		}
		// Outro evento da mesma issue abriu a tarefa primeiro: o comentário vai para ela.
		if task, err = a.noteTask(ctx, t, cred, in); err != nil {
			return err
		}
	}
	if err := a.countNote(ctx, task.ID); err != nil {
		return err
	}
	a.svc.Audit(ctx, owner, "task.instruction", task.ID, in.Author+": "+text)
	a.wg.Add(1)
	// Reabrir a sandbox leva mais do que o servidor espera pela resposta do webhook.
	go func() {
		defer a.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), a.ReadyTimeout+time.Minute)
		defer cancel()
		a.answer(ctx, t, cred, in, a.deliver(ctx, owner, t, task, in, notePrompt(t, in, task, text)))
	}()
	return nil
}

// countNote registra uma instrução e devolve ao agente as ações na issue.
// Acima do limite por hora, devolve ErrNoteIgnored.
func (a *Automation) countNote(ctx context.Context, taskID string) error {
	limits, err := a.svc.Limits(ctx)
	if err != nil {
		return err
	}
	a.events.Lock()
	defer a.events.Unlock()
	if a.notes == nil {
		a.notes = map[string][]time.Time{}
	}
	now := time.Now()
	recent := a.notes[taskID][:0]
	for _, at := range a.notes[taskID] {
		if now.Sub(at) < time.Hour {
			recent = append(recent, at)
		}
	}
	if len(recent) >= limits.NotesPerHour {
		return fmt.Errorf("%w: limite de %d comentários por hora nesta tarefa", ErrNoteIgnored, limits.NotesPerHour)
	}
	a.notes[taskID] = append(recent, now)
	delete(a.issueActions, taskID)
	return nil
}

// lockTask evita que dois comentários abram duas sandboxes para a mesma tarefa.
func (a *Automation) lockTask(id string) (unlock func()) {
	v, _ := a.taskLocks.LoadOrStore(id, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// answer conta, na mesma conversa, o que aconteceu com o comentário.
func (a *Automation) answer(ctx context.Context, t Trigger, cred GitCredential, in NoteInput, err error) {
	if err != nil {
		a.log.Error("não foi possível entregar o comentário ao agente", "gatilho", t.ID, "erro", err)
	}
	if t.Listen == ListenAll {
		return // nem todo comentário é para o agente: ele fala se tiver o que dizer
	}
	reply := "Recebido. O agente está cuidando disso e responde na issue."
	if in.IssueIID == 0 {
		reply = "Recebido. O agente está cuidando disso."
	}
	if err != nil {
		// O motivo pode ter dados do ambiente, e a issue pode ser pública.
		reply = "Não consegui levar este comentário ao agente. O motivo está no Remote Agents, em Configurações > Automação."
	}
	comment, number := a.clients[t.Provider].CommentMergeRequest, in.MRIID
	if in.IssueIID > 0 {
		comment, number = a.clients[t.Provider].CommentIssue, in.IssueIID
	}
	if err := comment(ctx, cred.BaseURL, cred.Token, in.Project, number, signed(reply)); err != nil {
		a.log.Warn("não foi possível responder ao comentário", "erro", err)
		if errors.Is(err, scm.ErrUnauthorized) {
			a.RecordEvent(ctx, t.ID, "atenção: o seu token não deixa o agente comentar; inclua a permissão Issues (leitura e escrita) e conecte de novo em Configurações. Motivo: "+err.Error())
		}
	}
}

// signed marca um texto como escrito pelo agente ou pela plataforma.
func signed(text string) string { return text + "\n\n" + agentMark }

// noteTask acha a tarefa pela issue comentada ou pelo branch do MR.
func (a *Automation) noteTask(ctx context.Context, t Trigger, cred GitCredential, in NoteInput) (Task, error) {
	if in.IssueIID > 0 {
		return a.store.FindTaskByIssue(ctx, t.ID, in.IssueIID)
	}
	branch := in.SourceBranch
	if branch == "" {
		var err error
		if branch, err = a.clients[t.Provider].MergeRequestBranch(ctx, cred.BaseURL, cred.Token, in.Project, in.MRIID); err != nil {
			return Task{}, fmt.Errorf("lendo o branch do MR: %w", err)
		}
	}
	return a.store.FindTaskByBranch(ctx, t.ID, branch)
}

// judge deixa com o agente a decisão de agir, quando ele recebe tudo.
const judge = "Você recebe todas as issues e todos os comentários deste repositório, também os que não são para você. Avalie primeiro se há algo útil a dizer ou fazer. Se não houver, termine sem comentar nem mudar nada."

// notePrompt diz ao agente de onde veio o texto. Nunca começa por "/" ou "!",
// que o Claude Code leria como comando.
func notePrompt(t Trigger, in NoteInput, task Task, text string) string {
	where := fmt.Sprintf("no MR !%d", in.MRIID)
	if t.Provider == ProviderGitHub {
		where = fmt.Sprintf("no PR #%d", in.MRIID)
	}
	if in.IssueIID > 0 {
		where = fmt.Sprintf("na issue #%d", in.IssueIID)
	}
	if in.Location != "" {
		where += ", sobre " + in.Location
	}
	end := "Termine com um resumo do que fez."
	if task.IssueIID > 0 {
		end = fmt.Sprintf("Quem comentou não vê este terminal: ao terminar, responda na issue #%d com a ferramenta comment_issue.", task.IssueIID)
	}
	if t.Listen == ListenAll {
		end = judge + " " + end
	}
	return fmt.Sprintf("Novo comentário de %s %s: %s\n\n%s", in.Author, where, text, end)
}

// deliver digita a mensagem na sessão da tarefa. Se ela terminou, reabre a
// mesma, com a mesma conversa; se a sandbox foi apagada, recomeça em outra.
func (a *Automation) deliver(ctx context.Context, owner User, t Trigger, task Task, in NoteInput, prompt string) error {
	defer a.lockTask(task.ID)()
	// A tarefa pode ter mudado de sessão enquanto esperava a vez.
	task, err := a.currentTask(ctx, task)
	if err != nil {
		return err
	}
	if task.Session != "" {
		err := a.sessions.SendInput(ctx, task.SandboxID, task.Session, strings.Join(strings.Fields(prompt), " "))
		if err == nil {
			if task.State == TaskRunning {
				return nil
			}
			return a.store.UpdateTask(ctx, task.ID, "", "", TaskRunning, "")
		}
		a.log.Info("sessão da tarefa indisponível; reabrindo", "tarefa", task.ID, "erro", err)
	}
	gone, err := a.sandboxGone(ctx, task)
	if err != nil {
		return a.fail(ctx, task, "", err)
	}
	session := sessionName(task)
	if gone {
		issue := IssueInput{Project: task.Project, IID: task.IssueIID, Title: task.Title, Description: in.Description, URL: task.IssueURL, Outsider: in.Outsider}
		return a.run(ctx, owner, t, task, session, RestartPrompt(t, task, issue, prompt))
	}
	if err := a.reopen(ctx, owner, t, task, session, prompt); err != nil {
		return a.fail(ctx, task, "", err)
	}
	return nil
}

// sessionName é sempre o mesmo para a tarefa: uma conversa, uma sessão.
func sessionName(task Task) string {
	if task.Session != "" {
		return task.Session
	}
	if task.IssueIID > 0 {
		return fmt.Sprintf("issue-%d", task.IssueIID)
	}
	return strings.TrimPrefix(task.Branch, "agent/")
}

func (a *Automation) currentTask(ctx context.Context, task Task) (Task, error) {
	if task.IssueIID > 0 {
		return a.store.FindTaskByIssue(ctx, task.TriggerID, task.IssueIID)
	}
	return a.store.FindTaskByBranch(ctx, task.TriggerID, task.Branch)
}

// sandboxGone informa se a sandbox da tarefa foi apagada ou nem chegou a existir.
func (a *Automation) sandboxGone(ctx context.Context, task Task) (bool, error) {
	if task.SandboxID == "" {
		return true, nil
	}
	sb, err := a.store.GetSandbox(ctx, task.SandboxID)
	if errors.Is(err, ErrNotFound) {
		return true, nil
	}
	return err == nil && sb.State == StateDeleting, err
}

// reopen continua a conversa da tarefa numa sessão nova da mesma sandbox.
func (a *Automation) reopen(ctx context.Context, owner User, t Trigger, task Task, session, prompt string) error {
	sb, err := a.store.GetSandbox(ctx, task.SandboxID)
	if err != nil {
		return err
	}
	if sb.State == StateSuspended || sb.State == StateFailed {
		if _, err := a.svc.Resume(ctx, owner, sb.ID); err != nil {
			return err
		}
	}
	if err := a.waitReady(ctx, sb.ID); err != nil {
		return err
	}
	if _, err := a.sessions.CreateSession(ctx, sb.ID, session, ClaudeCommand(t.PermissionMode, "--resume="+taskConversation(task.ID), prompt)); err != nil {
		// Retomar a sandbox pode ter trazido a sessão de volta, e a entrega pode ter
		// falhado só por um instante: o nome repetido impede uma segunda.
		if a.settle(ctx); a.sessions.SendInput(ctx, sb.ID, session, strings.Join(strings.Fields(prompt), " ")) != nil {
			return err
		}
	}
	return a.store.UpdateTask(ctx, task.ID, "", session, TaskRunning, "")
}

// settle espera o agente de uma sessão recém-aberta começar a ler o teclado.
func (a *Automation) settle(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(a.SettleTime):
	}
}

// restart recomeça a tarefa que falhou ou perdeu a sandbox, quando a label é
// posta de novo. A que ainda tem sandbox continua por comentários.
func (a *Automation) restart(ctx context.Context, owner User, t Trigger, task Task, in IssueInput) (Task, error) {
	gone, err := a.sandboxGone(ctx, task)
	if err != nil {
		return Task{}, err
	}
	if !gone {
		return Task{}, fmt.Errorf("%w: a issue #%d já tem uma tarefa", ErrConflict, in.IID)
	}
	if err := a.store.UpdateTask(ctx, task.ID, "", "", TaskStarting, ""); err != nil {
		return Task{}, err
	}
	a.svc.Audit(ctx, owner, "task.start", task.ID, fmt.Sprintf("%s#%d por %s, de novo", in.Project, in.IID, in.Author))
	a.launch(owner, t, task, fmt.Sprintf("issue-%d", in.IID), RestartPrompt(t, task, in, ""))
	task.State, task.Detail = TaskStarting, ""
	return task, nil
}

// startPrompt monta a primeira mensagem da tarefa de uma issue.
func startPrompt(t Trigger, task Task, in IssueInput, note string) string {
	prompt := IssuePrompt(in, task.Branch, t.Instructions)
	if t.Listen == ListenAll {
		prompt += "\n\n" + judge
	}
	if note != "" {
		prompt += "\n\nQuem acionou você foi este comentário, que vale mais que os passos acima:\n\n" + note
	}
	return prompt
}

// RestartPrompt recomeça uma tarefa cuja conversa se perdeu com a sandbox.
func RestartPrompt(t Trigger, task Task, issue IssueInput, note string) string {
	prompt := fmt.Sprintf("Você continua a tarefa \"%s\" do projeto %s. %s", task.Title, task.Project, unattended)
	if task.IssueIID > 0 {
		prompt = startPrompt(t, task, issue, "")
	}
	prompt += "\n\nEsta tarefa já tinha começado em outra sandbox, que foi apagada com a conversa."
	if task.Branch != "" {
		prompt += fmt.Sprintf(" Se o branch %s já existir no servidor, continue a partir dele.", task.Branch)
	}
	if note != "" {
		prompt += " O que motivou a retomada, e vale mais que os passos acima:\n\n" + note
	}
	return prompt
}
