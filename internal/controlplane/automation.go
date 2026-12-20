package controlplane

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"
)

// SessionCommands cria sessões e digita nelas (implementado pelo cliente do Relay).
type SessionCommands interface {
	CreateSession(ctx context.Context, sandboxID, name, command string) (string, error)
	SendInput(ctx context.Context, sandboxID, session, text string) error
}

// MRCommenter responde nos merge requests, com o token do dono do gatilho.
type MRCommenter interface {
	CommentMergeRequest(ctx context.Context, base, token, project string, iid int, text string) error
}

// GitLabAccounts traz a credencial e o usuário do GitLab de cada pessoa.
type GitLabAccounts interface {
	GitLab(ctx context.Context, userID string) (GitCredential, bool, error)
	GitLabUsername(ctx context.Context, userID string) (baseURL, username string, ok bool, err error)
}

// Modos de permissão aceitos para tarefas autônomas.
var permissionModes = map[string]bool{"bypassPermissions": true, "acceptEdits": true, "auto": true, "default": true}

// AgentCommandPrefix inicia um comentário que fala com o agente no MR.
const AgentCommandPrefix = "/agent"

// Automation executa tarefas autônomas disparadas por eventos externos.
type Automation struct {
	svc       *Service
	store     Store
	sessions  SessionCommands
	accounts  GitLabAccounts
	commenter MRCommenter
	log       *slog.Logger
	// ReadyTimeout limita a espera pela sandbox ficar pronta.
	ReadyTimeout time.Duration
	PollInterval time.Duration
	wg           sync.WaitGroup
}

// NewAutomation cria o executor de tarefas.
func NewAutomation(svc *Service, store Store, sessions SessionCommands, accounts GitLabAccounts, commenter MRCommenter, log *slog.Logger) *Automation {
	return &Automation{
		svc: svc, store: store, sessions: sessions, accounts: accounts, commenter: commenter, log: log,
		ReadyTimeout: 15 * time.Minute, PollInterval: 2 * time.Second,
	}
}

// Wait espera as tarefas em andamento (testes e desligamento).
func (a *Automation) Wait() { a.wg.Wait() }

// CreateTriggerRequest é o pedido de um novo gatilho.
type CreateTriggerRequest struct {
	RepoURL        string `json:"repoUrl"`
	Label          string `json:"label"`
	Blueprint      string `json:"blueprint"`
	PermissionMode string `json:"permissionMode"`
}

var labelPattern = regexp.MustCompile(`^[\p{L}\p{N} ._:/-]{1,64}$`)

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// CreateTrigger registra o gatilho e devolve o segredo do webhook (mostrado uma vez só).
func (a *Automation) CreateTrigger(ctx context.Context, user User, req CreateTriggerRequest) (Trigger, string, error) {
	if req.Label == "" {
		req.Label = "agent"
	}
	if req.PermissionMode == "" {
		req.PermissionMode = "bypassPermissions"
	}
	if req.RepoURL == "" || !labelPattern.MatchString(req.Label) || !permissionModes[req.PermissionMode] {
		return Trigger{}, "", fmt.Errorf("%w: informe o repositório, uma label válida e um modo de permissão aceito", ErrInvalidInput)
	}
	if err := validateRepo(CreateSandboxRequest{RepoURL: req.RepoURL}); err != nil {
		return Trigger{}, "", err
	}
	if _, err := a.svc.blueprint(ctx, req.Blueprint); err != nil {
		return Trigger{}, "", err
	}
	id, err1 := randomHex(8)
	secret, err2 := randomHex(24)
	if err := errors.Join(err1, err2); err != nil {
		return Trigger{}, "", err
	}
	t := Trigger{
		ID: "trg-" + id, OwnerID: user.ID, RepoURL: req.RepoURL, Label: req.Label,
		Blueprint: req.Blueprint, PermissionMode: req.PermissionMode, SecretHash: hashSecret(secret),
	}
	if err := a.store.CreateTrigger(ctx, t); err != nil {
		return Trigger{}, "", err
	}
	a.svc.Audit(ctx, user, "trigger.create", t.ID, req.RepoURL)
	created, err := a.store.GetTrigger(ctx, t.ID)
	return created, secret, err
}

// DeleteTrigger remove um gatilho do usuário (ou qualquer um, se admin).
func (a *Automation) DeleteTrigger(ctx context.Context, user User, id string) error {
	t, err := a.store.GetTrigger(ctx, id)
	if err != nil {
		return err
	}
	if t.OwnerID != user.ID && !user.IsAdmin() {
		return ErrNotFound
	}
	if err := a.store.DeleteTrigger(ctx, id); err != nil {
		return err
	}
	a.svc.Audit(ctx, user, "trigger.delete", id, "")
	return nil
}

// VerifyHook confere o segredo enviado pelo GitLab em tempo constante.
func (a *Automation) VerifyHook(ctx context.Context, triggerID, secret string) (Trigger, error) {
	t, err := a.store.GetTrigger(ctx, triggerID)
	if err != nil {
		return Trigger{}, ErrNotFound
	}
	if subtle.ConstantTimeCompare([]byte(hashSecret(secret)), []byte(t.SecretHash)) != 1 {
		return Trigger{}, ErrForbidden
	}
	return t, nil
}

// IssueInput é o que a automação precisa de uma issue.
type IssueInput struct {
	Project     string
	IID         int
	Title       string
	Description string
	URL         string
}

// TaskBranch é o branch de trabalho de uma issue.
func TaskBranch(iid int) string { return fmt.Sprintf("agent/issue-%d", iid) }

// StartIssueTask cria a tarefa da issue e a executa em segundo plano:
// sandbox nova do dono do gatilho, sessão com o Claude Code já com a tarefa.
// Uma mesma issue só dispara uma vez.
func (a *Automation) StartIssueTask(ctx context.Context, t Trigger, in IssueInput) (Task, error) {
	if _, err := a.store.FindTaskByIssue(ctx, in.Project, in.IID); err == nil {
		return Task{}, fmt.Errorf("%w: a issue #%d já tem uma tarefa", ErrConflict, in.IID)
	}
	owner, err := a.store.GetUser(ctx, t.OwnerID)
	if err != nil {
		return Task{}, err
	}
	id, err := randomHex(8)
	if err != nil {
		return Task{}, err
	}
	task := Task{
		ID: "tsk-" + id, TriggerID: t.ID, OwnerID: owner.ID, Project: in.Project, IssueIID: in.IID,
		IssueURL: in.URL, Title: in.Title, Branch: TaskBranch(in.IID), State: TaskStarting,
	}
	if err := a.store.CreateTask(ctx, task); err != nil {
		return Task{}, err
	}
	a.svc.Audit(ctx, owner, "task.start", task.ID, fmt.Sprintf("%s#%d", in.Project, in.IID))
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		bg, cancel := context.WithTimeout(context.Background(), a.ReadyTimeout+time.Minute)
		defer cancel()
		a.runIssueTask(bg, owner, t, task, in)
	}()
	return task, nil
}

func (a *Automation) fail(ctx context.Context, task Task, sandboxID string, err error) {
	a.log.Error("tarefa autônoma falhou", "tarefa", task.ID, "erro", err)
	_ = a.store.UpdateTask(ctx, task.ID, sandboxID, "", TaskFailed, err.Error())
}

func (a *Automation) runIssueTask(ctx context.Context, owner User, t Trigger, task Task, in IssueInput) {
	sb, err := a.svc.CreateSandbox(ctx, owner, CreateSandboxRequest{Blueprint: t.Blueprint, RepoURL: t.RepoURL})
	if err != nil {
		a.fail(ctx, task, "", fmt.Errorf("criando a sandbox: %w", err))
		return
	}
	_ = a.store.UpdateTask(ctx, task.ID, sb.ID, "", TaskStarting, "")
	if err := a.waitReady(ctx, sb.ID); err != nil {
		a.fail(ctx, task, sb.ID, err)
		return
	}
	session := fmt.Sprintf("issue-%d", in.IID)
	cmd := ClaudeCommand(t.PermissionMode, false, IssuePrompt(in, TaskBranch(in.IID)))
	if _, err := a.sessions.CreateSession(ctx, sb.ID, session, cmd); err != nil {
		a.fail(ctx, task, sb.ID, fmt.Errorf("abrindo a sessão do agente: %w", err))
		return
	}
	_ = a.store.UpdateTask(ctx, task.ID, sb.ID, session, TaskRunning, "")
}

// waitReady espera a sandbox rodar e o agentd conectar ao Relay.
func (a *Automation) waitReady(ctx context.Context, sandboxID string) error {
	deadline := time.Now().Add(a.ReadyTimeout)
	for time.Now().Before(deadline) {
		sb, err := a.store.GetSandbox(ctx, sandboxID)
		if err != nil {
			return err
		}
		if sb.State == StateFailed {
			return fmt.Errorf("a sandbox falhou: %s", sb.LastError)
		}
		if sb.State == StateRunning && a.svc.connected(ctx, sandboxID) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(a.PollInterval):
		}
	}
	return fmt.Errorf("a sandbox %s não ficou pronta a tempo", sandboxID)
}

// NoteInput é um comentário recebido num MR.
type NoteInput struct {
	Project      string
	MRIID        int
	SourceBranch string
	Author       string
	Body         string
}

// AgentInstruction extrai o texto depois de "/agent"; ok=false se não for para o agente.
func AgentInstruction(body string) (string, bool) {
	body = strings.TrimSpace(body)
	rest, ok := strings.CutPrefix(body, AgentCommandPrefix)
	if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\n') {
		return "", false
	}
	rest = strings.TrimSpace(rest)
	return rest, rest != ""
}

// HandleNote entrega ao agente uma instrução comentada no MR da tarefa.
// Só o dono do gatilho (pelo usuário do GitLab) pode comandar o agente.
func (a *Automation) HandleNote(ctx context.Context, t Trigger, in NoteInput) error {
	text, ok := AgentInstruction(in.Body)
	if !ok {
		return nil
	}
	task, err := a.store.FindTaskByBranch(ctx, in.Project, in.SourceBranch)
	if err != nil || task.TriggerID != t.ID {
		return nil // MR que não é de uma tarefa deste gatilho: ignora
	}
	base, username, ok, err := a.accounts.GitLabUsername(ctx, t.OwnerID)
	if err != nil {
		return err
	}
	if !ok || !strings.EqualFold(username, in.Author) {
		a.log.Warn("comando de agente de autor não autorizado ignorado", "autor", in.Author, "tarefa", task.ID)
		return ErrForbidden
	}
	owner, err := a.store.GetUser(ctx, t.OwnerID)
	if err != nil {
		return err
	}
	if err := a.deliver(ctx, owner, t, task, text); err != nil {
		return err
	}
	a.svc.Audit(ctx, owner, "task.instruction", task.ID, text)
	if cred, ok, _ := a.accounts.GitLab(ctx, t.OwnerID); ok {
		reply := "Instrução recebida. O agente vai continuar a partir dela; acompanhe ao vivo no Remote Agents (sessão `" + task.Session + "`)."
		if err := a.commenter.CommentMergeRequest(ctx, base, cred.Token, in.Project, in.MRIID, reply); err != nil {
			a.log.Warn("não foi possível responder no MR", "erro", err)
		}
	}
	return nil
}

// deliver digita a instrução na sessão; se ela não existe mais, abre outra
// continuando a conversa anterior do Claude Code.
func (a *Automation) deliver(ctx context.Context, owner User, t Trigger, task Task, text string) error {
	oneLine := strings.Join(strings.Fields(text), " ")
	err := a.sessions.SendInput(ctx, task.SandboxID, task.Session, oneLine)
	if err == nil {
		return nil
	}
	a.log.Info("sessão da tarefa indisponível; abrindo outra", "tarefa", task.ID, "erro", err)
	sb, gerr := a.store.GetSandbox(ctx, task.SandboxID)
	if gerr != nil {
		return fmt.Errorf("a sandbox da tarefa não existe mais: %w", gerr)
	}
	if sb.State == StateSuspended || sb.State == StateFailed {
		if _, err := a.svc.Resume(ctx, owner, sb.ID); err != nil {
			return err
		}
	}
	if err := a.waitReady(ctx, sb.ID); err != nil {
		return err
	}
	session := fmt.Sprintf("issue-%d-%d", task.IssueIID, time.Now().Unix()%100000)
	if _, err := a.sessions.CreateSession(ctx, sb.ID, session, ClaudeCommand(t.PermissionMode, true, text)); err != nil {
		return err
	}
	return a.store.UpdateTask(ctx, task.ID, "", session, TaskRunning, "")
}

// maxDescription limita o texto da issue no prompt (o restante fica no link).
const maxDescription = 6000

// IssuePrompt monta a tarefa entregue ao agente.
func IssuePrompt(in IssueInput, branch string) string {
	desc := strings.TrimSpace(in.Description)
	if len(desc) > maxDescription {
		desc = strings.ToValidUTF8(desc[:maxDescription], "") + "\n[descrição truncada; leia a issue completa no link]"
	}
	return fmt.Sprintf(`Você foi acionado automaticamente pela issue #%d do projeto %s: "%s".

%s

Link da issue: %s

Siga estes passos:
1. Crie o branch %s a partir do branch atual.
2. Implemente a solução seguindo as instruções do repositório. Rode lint e testes antes de concluir.
3. Faça commits pequenos, com mensagens claras, e envie o branch: git push -u origin %s
4. Abra um merge request com a ferramenta open_merge_request da plataforma Remote Agents: source_branch "%s", title "%s" e uma descrição em Markdown que termine com "Closes #%d". Ele nasce como rascunho.
5. Termine com um resumo do que foi feito. Novas instruções podem chegar por comentários no MR.`,
		in.IID, in.Project, in.Title, desc, in.URL, branch, branch, branch,
		strings.ReplaceAll(in.Title, `"`, `'`), in.IID)
}

// ClaudeCommand monta a linha que abre o Claude Code com o prompt.
// O prompt vai entre aspas ANSI-C ($'...') para caber numa linha do shell.
func ClaudeCommand(permissionMode string, continueConversation bool, prompt string) string {
	parts := []string{"claude"}
	if continueConversation {
		parts = append(parts, "--continue")
	}
	if permissionModes[permissionMode] && permissionMode != "default" {
		parts = append(parts, "--permission-mode", permissionMode)
	}
	return strings.Join(append(parts, AnsiCQuote(prompt)), " ")
}

// AnsiCQuote coloca s em $'...' escapando barras, aspas e quebras de linha.
func AnsiCQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return "$'" + r.Replace(s) + "'"
}

// ListTriggers devolve os gatilhos do usuário.
func (a *Automation) ListTriggers(ctx context.Context, user User) ([]Trigger, error) {
	return a.store.ListTriggers(ctx, user.ID)
}

// ListTasks devolve as tarefas do usuário (todas, se admin).
func (a *Automation) ListTasks(ctx context.Context, user User) ([]Task, error) {
	owner := user.ID
	if user.IsAdmin() {
		owner = ""
	}
	return a.store.ListTasks(ctx, owner)
}
