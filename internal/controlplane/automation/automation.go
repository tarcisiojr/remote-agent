// Package automation executa tarefas autônomas: recebe eventos de servidores de
// código, de ferramentas e do relógio, abre a sandbox e conversa com o agente.
package automation

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"remote-agents/internal/agenttoken"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/ids"
)

// AgentCommandPrefix é a marca padrão de um comentário para o agente.
const AgentCommandPrefix = "/agent"

// Store é o que a automação guarda e consulta.
type Store interface {
	cp.TriggerStore
	cp.TaskVariableStore
	cp.TaskStore
	cp.PlatformKeyStore
	cp.FlowStore
	cp.ReviewStore
	cp.FixStore
	cp.PrintPostStore
	SessionDrives(ctx context.Context, f cp.DriveFilter) ([]cp.SessionDrive, error)
	GetUser(ctx context.Context, id string) (cp.User, error)
	GetConnection(ctx context.Context, id string) (cp.Connection, error)
	GetSandbox(ctx context.Context, id string) (cp.Sandbox, error)
	ListSandboxes(ctx context.Context, reach cp.Reach) ([]cp.Sandbox, error)
	SetSandboxConnection(ctx context.Context, id, from, to string) error
	SetLinkState(ctx context.Context, ownerID, url, state string) error
}

// Deps é do que a automação precisa.
type Deps struct {
	// Keys derivam o segredo dos webhooks.
	Keys       agenttoken.Keys
	Sandboxes  *cp.Service
	Blueprints *blueprints.Library
	Store      Store
	Sessions   cp.SessionCommands
	// Typist digita só numa linha vazia; nil, a automação espera a sessão ficar parada.
	Typist   cp.Typist
	Accounts cp.GitAccounts
	SCM      scm.Registry
	Log      *slog.Logger
	// PublicURL é o endereço da interface, para os links que vão às issues.
	PublicURL string
	// Profiles atualiza a sandbox que já estava ligada quando a tarefa a pega;
	// nil deixa o perfil da partida dela.
	Profiles Refresher
	// Playbooks são os pedidos prontos; nil, os gatilhos só têm instruções soltas.
	Playbooks Playbooks
}

// Refresher leva a uma sandbox ligada o perfil de agora do dono dela.
type Refresher interface {
	Refresh(ctx context.Context, sandboxID string)
}

// Service executa tarefas autônomas disparadas por eventos externos.
type Service struct {
	cp.Background
	keys       agenttoken.Keys
	svc        *cp.Service
	blueprints *blueprints.Library
	store      Store
	sessions   cp.SessionCommands
	typist     cp.Typist
	accounts   cp.GitAccounts
	scm        scm.Registry
	profiles   Refresher
	playbooks  Playbooks
	log        *slog.Logger
	// PublicURL é o endereço da interface; vazio não publica links.
	PublicURL string
	// TeamChanged confere o que as sandboxes de um agendamento mostram a outras pessoas,
	// depois que ele as leva para outro time; nil não confere.
	TeamChanged func(context.Context)
	// ReadyTimeout limita a espera pela sandbox ficar pronta.
	ReadyTimeout time.Duration
	PollInterval time.Duration
	// SettleTime é quanto o agente leva para ler o teclado depois de abrir.
	SettleTime time.Duration
	// ReviewRetry é a primeira espera antes de tentar de novo uma revisão; as outras crescem.
	ReviewRetry time.Duration
	// FixSettle é a espera entre o fim de um pipeline e a leitura do CI: os outros do mesmo
	// commit costumam terminar ou começar junto.
	FixSettle time.Duration
	// FixTimeout limita uma conferência: a mudança lenta espera a próxima rodada.
	FixTimeout time.Duration
	taskLocks  sync.Map // por tarefa: uma abertura ou entrega de cada vez
	checks     sync.Map // por tarefa em espera: waitCheck, a conferência que falhou
	trying     sync.Map // por tarefa em espera: a que está sendo conferida para começar
	fixing     sync.Map // por ChangeFix: a conferência do CI em andamento
	fixTurns   chan struct{}
	placing    sync.Mutex // uma rodada de movimentos atrasados por vez
	boardTurns sync.Map   // boardTurn por gatilho
	queueTold  sync.Map   // por queueNotice: o que já foi avisado da fila do quadro
	warned     sync.Map   // por gatilho: a última parada avisada ao dono
}

// New cria o executor de tarefas.
func New(d Deps) *Service {
	return &Service{
		keys: d.Keys, svc: d.Sandboxes, blueprints: d.Blueprints, store: d.Store, sessions: d.Sessions, typist: d.Typist, accounts: d.Accounts, scm: d.SCM, profiles: d.Profiles, playbooks: d.Playbooks, log: d.Log, PublicURL: d.PublicURL,
		ReadyTimeout: 15 * time.Minute, PollInterval: 2 * time.Second, SettleTime: 8 * time.Second, ReviewRetry: time.Minute, FixSettle: 15 * time.Second, FixTimeout: 2 * time.Minute, fixTurns: make(chan struct{}, maxFixesAtOnce),
	}
}

// authorize devolve a conta do gatilho se author puder acioná-lo: o próprio dono
// ou alguém que ele liberou (cp.Commanders). Num repositório público qualquer
// pessoa abre uma issue já com label. O que a conta do time escreve devolve
// ErrAgentNote: ela obedeceria a si mesma.
func (a *Service) authorize(ctx context.Context, t cp.Trigger, author string) (cp.GitAccount, error) {
	account, err := a.accounts.TriggerAccount(ctx, t)
	if err != nil {
		return cp.GitAccount{}, err
	}
	if account.Commanders.IsRobot(author) {
		return cp.GitAccount{}, ErrAgentNote
	}
	if err := cp.CheckCommanders(t, account.Connection, account.Commanders); err != nil {
		return cp.GitAccount{}, err
	}
	if !canCommand(account, author) {
		a.log.Warn("evento de autor não autorizado ignorado", "autor", author, "gatilho", t.ID)
		return cp.GitAccount{}, cp.ErrForbidden
	}
	return account, nil
}

// canCommand diz se o usuário do servidor comanda o agente do gatilho que age
// com a conta.
func canCommand(account cp.GitAccount, username string) bool {
	return account.Commanders.Allows(username)
}

// IssueInput é o que a automação precisa de uma issue.
type IssueInput struct {
	Project     string
	IID         int
	Title       string
	Description string
	URL         string
	Author      string // quem abriu a issue, pôs a label ou moveu o cartão; vazio se não se sabe
	Opener      string // quem escreveu a issue; vazio se o evento não diz
	// How é como a pessoa pediu (cp.AskedByLabel e os outros); vazio, não se confere depois.
	How string
	// AskedAt é a hora do pedido no servidor de código; zero, agora.
	AskedAt time.Time
	// Outsider indica que o texto não é, com certeza, de quem comanda o agente.
	Outsider bool
	// Partial indica que a descrição vazia é porque não veio, e não porque a issue não tem.
	Partial bool
}

// TaskBranch é o branch de trabalho de uma issue.
func TaskBranch(iid int) string { return fmt.Sprintf("agent/issue-%d", iid) }

// owner devolve o dono do gatilho, se ele ainda tem acesso à plataforma.
func (a *Service) owner(ctx context.Context, t cp.Trigger) (cp.User, error) {
	u, err := a.store.GetUser(ctx, t.OwnerID)
	if err == nil {
		err = cp.CheckOperator(u)
	}
	return u, err
}

// StartIssueTask cria a tarefa da issue e a executa em segundo plano:
// sandbox nova do dono do gatilho, sessão com o Claude Code já com a tarefa.
// Uma issue tem uma tarefa só; pôr a label de novo recomeça a que parou.
func (a *Service) StartIssueTask(ctx context.Context, t cp.Trigger, in IssueInput) (cp.Task, error) {
	account, err := a.authorize(ctx, t, in.Author)
	if err != nil {
		return cp.Task{}, err
	}
	owner, err := a.owner(ctx, t)
	if err != nil {
		return cp.Task{}, err
	}
	in.Outsider = !canCommand(account, in.Opener)
	if old, err := a.store.FindTaskByIssue(ctx, t.ID, in.IID); err == nil {
		return a.restart(ctx, owner, t, old, in)
	}
	return a.startIssue(ctx, owner, t, in, "")
}

// startIssue abre a tarefa de uma issue que ainda não tem uma. note é o
// comentário que a acionou, se foi um.
func (a *Service) startIssue(ctx context.Context, owner cp.User, t cp.Trigger, in IssueInput, note string) (cp.Task, error) {
	task, err := a.createIssueTask(ctx, owner, t, in)
	if err != nil {
		return cp.Task{}, err
	}
	a.launch(owner, t, task, fmt.Sprintf("issue-%d", in.IID), startPrompt(t, task, in, note))
	return task, nil
}

func (a *Service) createIssueTask(ctx context.Context, owner cp.User, t cp.Trigger, in IssueInput) (cp.Task, error) {
	task := cp.Task{
		ID: ids.New("tsk-"), TriggerID: t.ID, OwnerID: owner.ID, Project: in.Project, IssueIID: in.IID,
		IssueURL: in.URL, Title: in.Title, Branch: TaskBranch(in.IID), State: cp.TaskStarting, RequestedBy: in.Author,
		TaskWait: cp.TaskWait{How: in.How, IssueSum: cp.IssueSum(in.Title, in.Description)},
	}
	if !in.AskedAt.IsZero() {
		task.AskedAt = &in.AskedAt
	}
	if err := a.store.CreateTask(ctx, task); err != nil {
		return cp.Task{}, err
	}
	a.svc.Audit(ctx, owner, "task.start", task.ID, fmt.Sprintf("%s#%d por %s", in.Project, in.IID, cmp.Or(in.Author, "alguém")))
	a.countPlaybook(ctx, t)
	return task, nil
}

// launch executa a tarefa em segundo plano: sandbox nova e sessão com o agente.
func (a *Service) launch(owner cp.User, t cp.Trigger, task cp.Task, session, prompt string) {
	a.inBackground(func(ctx context.Context) {
		defer a.lockTask(task.ID)()
		_ = a.run(ctx, owner, t, task, session, prompt) // a falha já está na tarefa
	})
}

// inBackground executa fn com o tempo de uma sandbox ficar pronta.
func (a *Service) inBackground(fn func(ctx context.Context)) { a.Go(a.ReadyTimeout+time.Minute, fn) }

func (a *Service) fail(ctx context.Context, task cp.Task, sandboxID string, err error) error {
	a.log.Error("tarefa autônoma falhou", "tarefa", task.ID, "erro", err)
	if a.endAsked(ctx, task) { // a pessoa já a tinha dado por concluída
		return err
	}
	_ = a.store.UpdateTask(ctx, task.ID, sandboxID, "", cp.TaskFailed, err.Error())
	a.svc.NotifyTaskFailed(task.OwnerID, task.Title, err.Error(), task.IssueURL)
	a.stageFailed(ctx, task)
	return err
}

func (a *Service) run(ctx context.Context, owner cp.User, t cp.Trigger, task cp.Task, session, prompt string) error {
	sb, err := a.openSandbox(ctx, owner, t, task, t.Blueprint)
	if err != nil && t.Blueprint == cp.AutoBlueprint && sb.ID != "" {
		// Um blueprint preparado por agente que não sobe não pode parar o repositório.
		if def, defErr := a.blueprints.Default(ctx); defErr == nil && def.ID != sb.Blueprint {
			a.log.Warn("o blueprint automático não subiu; usando o padrão", "tarefa", task.ID, "blueprint", sb.Blueprint, "erro", err)
			sb, err = a.openSandbox(ctx, owner, t, task, def.ID)
		}
	}
	if a.waits(ctx, task, prompt, err) {
		return nil
	}
	if err != nil {
		return a.fail(ctx, task, sb.ID, err)
	}
	cmd, err := a.taskCommand(ctx, t, task, sb, false, prompt)
	if err != nil {
		a.discard(ctx, owner, sb.ID)
		return a.fail(ctx, task, sb.ID, fmt.Errorf("escolhendo o agente da tarefa: %w", err))
	}
	a.setStage(ctx, task, cp.StageWorking) // antes: o agente pode perguntar em seguida
	if _, err := a.svc.OpenSession(ctx, a.sessions, sb, cp.SessionRequest{Name: session, Launch: cmd, Mark: a.svc.TaskMark(ctx, t, task, owner)}); err != nil {
		a.discard(ctx, owner, sb.ID)
		return a.fail(ctx, task, sb.ID, fmt.Errorf("abrindo a sessão do agente: %w", err))
	}
	if err := a.store.UpdateTask(ctx, task.ID, sb.ID, session, cp.TaskRunning, ""); err != nil {
		return err
	}
	task.SandboxID, task.Session = sb.ID, session
	a.announce(ctx, t, task)
	return nil
}

// openSandbox cria a sandbox da tarefa e espera por ela. Se ela não subir, é
// apagada, e o erro vem com a sandbox que falhou.
func (a *Service) openSandbox(ctx context.Context, owner cp.User, t cp.Trigger, task cp.Task, blueprint string) (cp.Sandbox, error) {
	conn, err := a.accounts.TriggerConnection(ctx, t)
	if err != nil && !cp.NoAccount(err) { // sem conta, o repositório pode ser público
		return cp.Sandbox{}, fmt.Errorf("escolhendo a conta de código: %w", err)
	}
	if sb, ok := a.claimWarm(ctx, owner, t, task, blueprint, conn.ID); ok {
		return sb, nil
	}
	sb, err := a.svc.CreateSandbox(ctx, owner, cp.CreateSandboxRequest{Title: taskTitle(task.Title), Auto: true, Agent: t.Agent, Blueprint: blueprint, RepoURL: t.RepoURL, ConnectionID: conn.ID, TeamID: t.TeamID, OwnVariables: t.OwnVariables})
	if err != nil {
		return cp.Sandbox{}, fmt.Errorf("criando a sandbox: %w", err)
	}
	if err = a.assign(ctx, t, task, sb); err == nil {
		err = a.waitReady(ctx, sb.ID)
	}
	if err != nil {
		a.discard(ctx, owner, sb.ID)
		return sb, err
	}
	return sb, nil
}

// assign liga a sandbox à tarefa. A partir daí ela segue a conta do gatilho
// sozinha; a troca feita entre escolher a sandbox e ligá-la é alcançada aqui.
func (a *Service) assign(ctx context.Context, t cp.Trigger, task cp.Task, sb cp.Sandbox) error {
	if err := a.store.UpdateTask(ctx, task.ID, sb.ID, "", cp.TaskStarting, ""); err != nil {
		return err
	}
	for {
		now, err := a.store.GetTrigger(ctx, t.ID)
		if errors.Is(err, cp.ErrNotFound) { // apagado: a tarefa termina com a conta que tem
			return nil
		}
		if err != nil {
			return err
		}
		if now.ConnectionID == "" || now.ConnectionID == sb.ConnectionID || now.RepoURL != sb.RepoURL {
			return nil
		}
		err = a.store.SetSandboxConnection(ctx, sb.ID, sb.ConnectionID, now.ConnectionID)
		if errors.Is(err, cp.ErrConflict) && sb.ConnectionID != "" { // a pessoa escolheu outra para a sandbox
			return nil
		}
		if err != nil && !errors.Is(err, cp.ErrConflict) {
			return err
		}
		// Confere de novo: o gatilho pode ter mudado outra vez, ou o primeiro uso
		// ter escolhido a conta da sandbox.
		if sb, err = a.store.GetSandbox(ctx, sb.ID); err != nil {
			return err
		}
	}
}

// discard apaga a sandbox em que o agente nem começou: ela não tem trabalho a
// perder, ocuparia o limite da pessoa e impediria a tarefa de recomeçar.
func (a *Service) discard(ctx context.Context, owner cp.User, sandboxID string) {
	if err := a.svc.Delete(ctx, owner, sandboxID); err != nil {
		a.log.Warn("não foi possível apagar a sandbox que falhou", "sandbox", sandboxID, "erro", err)
	}
}

// waitReady espera a sandbox rodar e o agentd conectar ao Relay.
func (a *Service) waitReady(ctx context.Context, sandboxID string) error {
	deadline := time.Now().Add(a.ReadyTimeout)
	for time.Now().Before(deadline) {
		sb, err := a.store.GetSandbox(ctx, sandboxID)
		if err != nil {
			return err
		}
		if sb.State == cp.StateFailed {
			return fmt.Errorf("a sandbox falhou: %s", sb.LastError)
		}
		if sb.State == cp.StateSuspended { // a retomada foi recusada
			return fmt.Errorf("a sandbox não ligou: %s", sb.LastError)
		}
		if sb.State == cp.StateRunning {
			if _, connected, _ := a.svc.Live(ctx, sandboxID); connected {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(a.PollInterval):
		}
	}
	return fmt.Errorf("a sandbox %s não ficou pronta a tempo", sandboxID)
}

// taskCommand monta o comando do agente do gatilho para a tarefa. resume
// continua a conversa dela em vez de começá-la.
func (a *Service) taskCommand(ctx context.Context, t cp.Trigger, task cp.Task, sb cp.Sandbox, resume bool, prompt string) (cp.AgentLaunch, error) {
	return a.svc.TaskCommand(ctx, sb, cp.TaskCommandRequest{
		Agent: t.Agent, PermissionMode: t.PermissionMode, Conversation: taskConversation(task.ID),
		Resume: resume, Prompt: prompt, Fresh: resumePrompt(task, prompt),
	})
}

// taskConversation é o id (UUID) da conversa da tarefa no Claude Code. Com ele,
// uma instrução nova continua a conversa certa, mesmo com outras na sandbox.
func taskConversation(taskID string) string {
	sum := sha256.Sum256([]byte("conversa:" + taskID))
	return ids.FormatUUID([16]byte(sum[:16]))
}

// PageTasks devolve um trecho das tarefas do usuário (todas, se admin).
func (a *Service) PageTasks(ctx context.Context, user cp.User, q cp.PageQuery) ([]cp.Task, error) {
	return a.store.PageTasks(ctx, cp.ReachOf(user, cp.ViewTask), q)
}
