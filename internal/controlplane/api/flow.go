package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/automation"
)

// flowRoutes configura o acompanhamento das tarefas pelo quadro do git.
func (a *AutomationRoutes) flowRoutes(mux *http.ServeMux, s *Server) {
	read, write := []cp.Scope{cp.TriggersRead}, []cp.Scope{cp.TriggersWrite}
	needs := []string{"boardId", "stages"}
	s.routes(mux,
		route{
			pattern: "GET /api/v1/triggers/{id}/boards", summary: "Lista os quadros que o gatilho pode acompanhar", handler: a.listBoards, scopes: read, list: &boardList, out: automation.BoardChoice{},
			note: "Lidos agora no servidor de código, com a conta do dono do gatilho. `suggested` traz a coluna de nome parecido para cada etapa. Se o gatilho age com a conta do time, um token de API recebe 403.",
		},
		route{
			pattern: "POST /api/v1/triggers/{id}/flow/check", summary: "Confere um fluxo sem ligá-lo", handler: a.checkFlow, scopes: write, body: automation.FlowRequest{}, needs: needs[:1], out: automation.FlowCheck{},
			note: "Diz o que impede de ligar, o que merece atenção e quantos cartões já estão na fila. Se o gatilho age com a conta do time, um token de API recebe 403.",
		},
		route{
			pattern: "PUT /api/v1/triggers/{id}/flow", summary: "Acompanha as tarefas do gatilho por um quadro", handler: a.setFlow, scopes: write, body: automation.FlowRequest{}, needs: needs, out: triggerView{},
			note: "`stages` liga cada etapa ao ID de uma coluna: `queue` (obrigatória), `working`, `waiting`, `review`, `done` e `failed`. Os cartões que já estão na fila só começam com `startQueued`. Se o gatilho age com a conta do time, um token de API não o altera (403).",
		},
		route{pattern: "DELETE /api/v1/triggers/{id}/flow", summary: "Deixa de acompanhar o quadro", note: "As tarefas continuam; os cartões param de andar. Se o gatilho age com a conta do time, um token de API não o altera (403).", handler: a.clearFlow, scopes: write, out: triggerView{}},
	)
}

func (a *AutomationRoutes) listBoards(w http.ResponseWriter, r *http.Request) {
	boards, err := a.Automation.FlowBoards(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, boardList, boards)
}

func (a *AutomationRoutes) checkFlow(w http.ResponseWriter, r *http.Request) {
	var req automation.FlowRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	check, err := a.Automation.CheckFlow(r.Context(), UserFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, check)
}

func (a *AutomationRoutes) setFlow(w http.ResponseWriter, r *http.Request) {
	var req automation.FlowRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	t, err := a.Automation.SetFlow(r.Context(), UserFrom(r), r.PathValue("id"), req)
	a.writeTrigger(w, r, t, err)
}

func (a *AutomationRoutes) clearFlow(w http.ResponseWriter, r *http.Request) {
	t, err := a.Automation.ClearFlow(r.Context(), UserFrom(r), r.PathValue("id"))
	a.writeTrigger(w, r, t, err)
}

// writeTrigger responde o gatilho que acabou de mudar.
func (a *AutomationRoutes) writeTrigger(w http.ResponseWriter, r *http.Request, t cp.Trigger, err error) {
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.view(r, t, a.server.svc.OwnerNames(r.Context())(t.OwnerID), a.state(r, t)))
}
