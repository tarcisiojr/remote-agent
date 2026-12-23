package api

import (
	"net/http"
	"slices"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
)

// AutomationRoutes expõe gatilhos, tarefas e o endpoint dos webhooks.
type AutomationRoutes struct {
	Automation *automation.Service
	// HookBaseURL é a URL pública do control plane, usada para montar a URL do webhook.
	HookBaseURL string

	server *Server
}

// Register adiciona as rotas.
func (a *AutomationRoutes) Register(mux *http.ServeMux, s *Server) {
	a.server, s.automation = s, a.Automation
	read, write := []cp.Scope{cp.TriggersRead}, []cp.Scope{cp.TriggersWrite}
	s.routes(mux,
		route{pattern: "GET /api/v1/triggers", summary: "Lista os gatilhos", handler: a.listTriggers, scopes: read, list: &triggerList, out: triggerView{}},
		route{
			pattern: "POST /api/v1/triggers", summary: "Cria um gatilho", handler: a.createTrigger, scopes: write,
			note: "`repoUrl` é obrigatório quando `source` falta: o gatilho é do servidor de código. Com `source` (uma ferramenta), `name` é obrigatório, " +
				"`repoUrl` é opcional e, na origem `custom`, `instructions` também é obrigatório.\n\nAs tarefas nascem sem as variáveis do dono; com `variables`, ele escolhe quais, só pelo navegador.\n\nO `secret` do webhook só volta pelo navegador: um token de API não o recebe.",
			body: automation.CreateTriggerRequest{}, needs: []string{"blueprint"}, status: http.StatusCreated, out: triggerView{},
		},
		route{pattern: "GET /api/v1/triggers/{id}/webhook", summary: "Mostra ao dono o endereço e o segredo do webhook", handler: a.triggerWebhook, out: triggerView{}},
		route{pattern: "PATCH /api/v1/triggers/{id}", summary: "Muda os campos enviados", note: "Trocar a conta de código (`connectionId`) e as variáveis do dono que as tarefas recebem (`variables`) é só pelo navegador, e só pelo dono. Se o gatilho age com a conta do time, um token de API não o altera (403).", handler: a.patchTrigger, scopes: write, body: automation.TriggerPatch{}, out: triggerView{}},
		route{
			pattern: "GET /api/v1/triggers/{id}/print-audience", summary: "Diz quem veria os prints que o agente publicasse", handler: a.triggerPrintAudience, scopes: read, out: automation.PrintAudience{},
			note: "`audience` é o que `prints.audience` precisa repetir ao ligar a publicação: `project`, `internal`, `link` ou `public`.",
		},
		route{
			pattern: "GET /api/v1/print-audience", summary: "Diz o mesmo antes de criar o gatilho", handler: a.newPrintAudience, out: automation.PrintAudience{},
			query: []param{{name: "repoUrl", about: "O repositório", required: true}, {name: "teamId", about: "O time do gatilho"}, {name: "connectionId", about: "A conta de código dele"}},
		},
		route{pattern: "GET /api/v1/triggers/{id}/reviews", summary: "Lista as últimas revisões de código de um gatilho", handler: a.listReviews, scopes: read, list: &reviewList, out: reviewView{}},
		route{pattern: "DELETE /api/v1/triggers/{id}", summary: "Apaga um gatilho", handler: a.deleteTrigger, scopes: write},
		route{pattern: "GET /api/v1/tasks", summary: "Lista as tarefas dos agentes", handler: a.listTasks, scopes: []cp.Scope{cp.TasksRead}, list: &taskList, out: taskView{}},
	)
	a.queueRoutes(mux, s)
	a.scheduleRoutes(mux, s)
	a.flowRoutes(mux, s)
	// Chamados de fora: autenticados pelo segredo do gatilho, não por sessão.
	mux.HandleFunc("POST /api/hooks/{provider}/{id}", a.repoHook)
	mux.HandleFunc("POST /api/hooks/events/{id}", a.toolHook)
}

func (a *AutomationRoutes) hookURL(t cp.Trigger) string {
	route := t.Provider
	if t.IsTool() {
		route = "events"
	}
	return strings.TrimRight(a.HookBaseURL, "/") + "/api/hooks/" + route + "/" + t.ID
}

type triggerView struct {
	cp.Trigger
	OwnerName  string      `json:"ownerName"`
	Can        []cp.Action `json:"can"`
	WebhookURL string      `json:"webhookUrl"`
	// ConnectionID é a conta de código do gatilho, só para quem pode trocá-la.
	ConnectionID string `json:"connectionId,omitempty"`
	// VariablesMode é quais variáveis do dono as tarefas recebem: none, named ou all.
	VariablesMode cp.VariableMode `json:"variablesMode"`
	// Variables é a mesma escolha com os nomes, só para o dono.
	Variables *cp.VariableChoice `json:"variables,omitempty"`
	// Secret só é preenchido na criação e na consulta do webhook, pelo dono.
	Secret string `json:"secret,omitempty"`
	// Blocked diz por que o gatilho está parado: o repositório saiu da lista da
	// organização, do time ou da conta, a conta sumiu ou ninguém o comanda.
	// Vazio, ele trabalha.
	Blocked string `json:"blocked"`
	// TeamAccount é o usuário da conta do time com que ele age; vazio, é uma do dono.
	TeamAccount string `json:"teamAccount,omitempty"`
	// Commanders é quem comanda o agente, só para o dono.
	Commanders []string `json:"commanders,omitempty"`
	// IgnoredUsers são os liberados que não comandam: são contas do time.
	IgnoredUsers []string `json:"ignoredUsers,omitempty"`
}

func (a *AutomationRoutes) view(r *http.Request, t cp.Trigger, owner string, state cp.TriggerState) triggerView {
	state = forToken(r, state)
	v := triggerView{Blocked: state.Blocked, TeamAccount: state.TeamAccount, IgnoredUsers: state.Commanders.Ignored, Trigger: t, OwnerName: owner, Can: cp.Allowed(UserFrom(r), "trigger:", t.Resource()), WebhookURL: a.hookURL(t), ConnectionID: ownConnection(r, t), VariablesMode: t.OwnVariables.Mode, Variables: ownVariables(r, t)}
	if cp.Can(UserFrom(r), cp.LendTrigger, t.Resource()) { // tem os usuários das contas pessoais do dono
		v.Commanders = state.Commanders.Users
	}
	return v
}

// forToken tira da situação as contas do time, que um token de API não vê.
func forToken(r *http.Request, state cp.TriggerState) cp.TriggerState {
	if UserFrom(r).Token != nil {
		state.TeamAccount, state.Commanders.Ignored = "", nil
	}
	return state
}

// state é a situação do gatilho. Quem chama já fez o que foi pedido: não
// conseguir saber fica no registro, e não vira erro.
func (a *AutomationRoutes) state(r *http.Request, t cp.Trigger) cp.TriggerState {
	states, err := a.Automation.States(r.Context(), t)
	if err != nil {
		a.server.log.WarnContext(r.Context(), "não foi possível conferir a situação do gatilho", "gatilho", t.ID, "erro", err)
		return cp.TriggerState{}
	}
	return states[0]
}

// ownConnection é a conta de código do gatilho, vazia para quem não a escolhe.
func ownConnection(r *http.Request, t cp.Trigger) string {
	if cp.Can(UserFrom(r), cp.ChooseTriggerAccount, t.Resource()) {
		return t.ConnectionID
	}
	return ""
}

// ownVariables é a escolha das variáveis com os nomes, ausente para quem não a faz.
func ownVariables(r *http.Request, t cp.Trigger) *cp.VariableChoice {
	if cp.Can(UserFrom(r), cp.ChooseTriggerVariables, t.Resource()) {
		return &t.OwnVariables
	}
	return nil
}

func (a *AutomationRoutes) listTriggers(w http.ResponseWriter, r *http.Request) {
	list, err := a.Automation.ListTriggers(r.Context(), UserFrom(r))
	var states []cp.TriggerState
	if err == nil {
		states, err = a.Automation.States(r.Context(), list...)
	}
	if err != nil {
		writeDomainError(w, err)
		return
	}
	names, items := a.server.svc.OwnerNames(r.Context()), make([]triggerView, 0, len(list))
	for i, t := range list {
		items = append(items, a.view(r, t, names(t.OwnerID), states[i]))
	}
	writeList(w, r, triggerList, items)
}

func (a *AutomationRoutes) createTrigger(w http.ResponseWriter, r *http.Request) {
	var req automation.CreateTriggerRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	t, secret, err := a.Automation.CreateTrigger(r.Context(), UserFrom(r), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	view := a.view(r, t, UserFrom(r).Name, a.state(r, t))
	if cp.Can(UserFrom(r), cp.ReadTriggerSecret, t.Resource()) {
		view.Secret = secret
	}
	writeJSON(w, http.StatusCreated, view)
}

func (a *AutomationRoutes) triggerPrintAudience(w http.ResponseWriter, r *http.Request) {
	out, err := a.Automation.TriggerPrintAudience(r.Context(), UserFrom(r), r.PathValue("id"))
	writeAudience(w, out, err)
}

func (a *AutomationRoutes) newPrintAudience(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	out, err := a.Automation.NewPrintAudience(r.Context(), UserFrom(r), q.Get("repoUrl"), q.Get("teamId"), q.Get("connectionId"))
	writeAudience(w, out, err)
}

func writeAudience(w http.ResponseWriter, out automation.PrintAudience, err error) {
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// triggerWebhook mostra ao dono o que configurar no servidor de código.
func (a *AutomationRoutes) triggerWebhook(w http.ResponseWriter, r *http.Request) {
	t, secret, err := a.Automation.WebhookSecret(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	view := a.view(r, t, UserFrom(r).Name, a.state(r, t))
	view.Secret = secret
	writeJSON(w, http.StatusOK, view)
}

// patchTrigger muda só os campos enviados.
func (a *AutomationRoutes) patchTrigger(w http.ResponseWriter, r *http.Request) {
	var req automation.TriggerPatch
	if !DecodeJSON(w, r, &req) {
		return
	}
	t, err := a.Automation.UpdateTrigger(r.Context(), UserFrom(r), r.PathValue("id"), req)
	a.writeTrigger(w, r, t, err)
}

func (a *AutomationRoutes) deleteTrigger(w http.ResponseWriter, r *http.Request) {
	if err := a.Automation.DeleteTrigger(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// taskView é a tarefa com o que quem pediu pode fazer nela.
type taskView struct {
	cp.Task
	Can []cp.Action `json:"can"`
	// Board é onde a tarefa está no quadro; ausente, nenhum a acompanha.
	Board *automation.TaskBoard `json:"board,omitempty"`
	// Fix é o CI do MR ou PR da tarefa; ausente, a plataforma não o acompanha.
	Fix *automation.TaskFix `json:"fix,omitempty"`
}

func (a *AutomationRoutes) listTasks(w http.ResponseWriter, r *http.Request) {
	user := UserFrom(r)
	writePage(w, r, taskList, func(q cp.PageQuery) ([]taskView, error) {
		tasks, err := a.Automation.PageTasks(r.Context(), user, q)
		if err != nil {
			return nil, err
		}
		boards, err := a.Automation.TaskBoards(r.Context(), tasks)
		if err != nil {
			return nil, err
		}
		fixes, err := a.Automation.TaskFixes(r.Context(), tasks)
		if err != nil {
			return nil, err
		}
		views := make([]taskView, 0, len(tasks))
		for i, t := range tasks {
			can := cp.Allowed(user, "task:", t.Resource())
			if t.State != cp.TaskWaiting { // só se cancela a que ainda não começou
				can = slices.DeleteFunc(can, func(a cp.Action) bool { return a == cp.CancelTask })
			}
			views = append(views, taskView{t, can, boards[i], fixes[i]})
		}
		return views, nil
	}, func(t taskView) cp.Position { return cp.Position{At: t.CreatedAt, ID: t.ID} })
}
