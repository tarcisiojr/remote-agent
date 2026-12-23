package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

// sandboxRoutes expõe as sandboxes, as sessões delas e o que passa pelo Relay.
func (s *Server) sandboxRoutes(mux *http.ServeMux) {
	read, write := []cp.Scope{cp.SandboxesRead}, []cp.Scope{cp.SandboxesWrite}
	s.routes(mux,
		route{pattern: "GET /api/v1/sandboxes", summary: "Lista as sandboxes", handler: s.handleListSandboxes, scopes: read, list: &sandboxList, out: cp.SandboxView{}},
		route{
			pattern: "POST /api/v1/sandboxes", summary: "Cria uma sandbox", handler: s.handleCreateSandbox, scopes: write,
			note: "Responde antes de ela ficar pronta: consulte-a até `state` ser `running` e `connected`, verdadeiro.",
			body: newSandboxRequest{}, needs: []string{"blueprint"}, status: http.StatusAccepted, out: cp.Sandbox{},
		},
		route{
			pattern: "GET /api/v1/sandboxes/{id}", summary: "Mostra uma sandbox", handler: s.handleGetSandbox, scopes: read,
			query: []param{{name: paramExpand, about: "O que trazer junto, separado por vírgula: links, activity"}}, out: sandboxDetail{},
		},
		route{
			pattern: "GET /api/v1/sandboxes/{id}/changes", summary: "Mostra o que mudou no workspace", handler: s.handleChanges, scopes: read,
			note:  "Os commits, os arquivos e o diário do agente ou, com `path`, o diff de um arquivo.",
			query: []param{{name: "path", about: "Arquivo de que se quer o diff"}}, out: protocol.Changes{}, orOut: protocol.FileDiff{},
		},
		route{pattern: "PATCH /api/v1/sandboxes/{id}", summary: "Muda o título, a conta de código, o tamanho ou o ciclo de vida",
			note: "Trocar a conta (`connectionId`) é só pelo navegador. `size` vale quando a sandbox for retomada; `pinned` impede a exclusão automática, e `keepOnSeconds`, a suspensão por falta de uso.", handler: s.handlePatchSandbox, scopes: write, body: sandboxPatch{}, out: cp.SandboxView{}},
		route{pattern: "POST /api/v1/sandboxes/{id}/suspend", summary: "Suspende", handler: s.handleSuspend, scopes: write, status: http.StatusAccepted, out: cp.Sandbox{}},
		route{pattern: "POST /api/v1/sandboxes/{id}/resume", summary: "Retoma", handler: s.handleResume, scopes: write, status: http.StatusAccepted, out: cp.Sandbox{}},
		route{pattern: "DELETE /api/v1/sandboxes/{id}", summary: "Apaga a sandbox e o workspace dela", handler: s.handleDelete, scopes: write, status: http.StatusAccepted},
		route{
			pattern: "POST /api/v1/sandboxes/{id}/blueprints", summary: "Salva a sandbox como blueprint", handler: s.handleSaveBlueprint,
			scopes: []cp.Scope{cp.SandboxesWrite, cp.BlueprintsWrite},
			body:   blueprints.SaveRequest{}, needs: []string{"name"}, status: http.StatusCreated, out: cp.Blueprint{},
		},
		route{
			pattern: "POST /api/v1/sandboxes/{id}/merge-requests", summary: "Abre um MR ou PR do repositório da sandbox", handler: s.handleOpenMergeRequest, scopes: write,
			note: "Usa a conta de código da pessoa. A branch de origem já precisa estar no servidor.",
			body: scm.MergeRequest{}, needs: []string{"sourceBranch", "targetBranch", "title"}, status: http.StatusCreated, out: scm.CreatedMR{},
		},
		route{pattern: "POST /api/v1/sandboxes/{id}/previews", summary: "Abre uma porta no navegador", handler: s.handlePreview, body: previewPort{}, needs: []string{"port"}, out: previewLinkView{}},
		route{
			pattern: "GET /api/v1/sandboxes/{id}/previews/{port}", summary: "Endereço fixo de uma porta", handler: s.handleOpenPreview,
			note: "Responde páginas, e não JSON: é o navegador que o abre.", ownLogin: true, status: http.StatusSeeOther,
		},

		// Rotas atendidas pelo Relay, depois de conferir usuário e posse da sandbox.
		// Criar sessão não é repassado: o control plane escolhe o agente do blueprint.
		route{
			pattern: "POST /api/v1/sandboxes/{id}/sessions", summary: "Abre uma sessão com um agente", handler: s.handleCreateSession, scopes: write,
			note: "Com `withBrief`, só pelo navegador, ela começa com o resumo de quem passou o trabalho adiante; o texto vem do servidor. Com `prompt`, também só pelo navegador, começa com esse pedido; com `withPrompt`, com o que foi guardado ao criar a sandbox, que só serve uma vez.",
			body: newSession{}, status: http.StatusCreated, out: createdSession{},
		},
		route{
			pattern: "GET /api/v1/sandboxes/{id}/prompt", summary: "Mostra o pedido com que a primeira sessão começa", handler: s.handleFirstPrompt,
			note: "Só para quem é dono dela; 404 se não há pedido ou se ele já foi usado. `agent` é o que o playbook sugeriu, se sugeriu algum.", out: cp.FirstPrompt{},
		},
		route{pattern: "DELETE /api/v1/sandboxes/{id}/sessions/{name}", summary: "Encerra uma sessão", handler: s.handleKillSession, scopes: write},
		route{
			pattern: "GET /api/v1/sandboxes/{id}/sessions/{name}/terminal", summary: "Conecta ao terminal da sessão", handler: s.relayed(""),
			note: "WebSocket: a origem do navegador é conferida.", status: http.StatusSwitchingProtocols,
		},
		route{
			pattern: "POST /api/v1/sandboxes/{id}/uploads", summary: "Envia um anexo", handler: s.relayed("attachment.upload"),
			note:  "Com `session`, quem o dono deixar ver os anexos daquela sessão também o vê.",
			query: []param{{name: "name", about: "Nome do arquivo", required: true}, {name: "session", about: "Sessão em que foi anexado"}}, bodyMedia: "application/octet-stream",
			status: http.StatusCreated, out: uploadedFile{},
		},
	)
}

// uploadedFile é a resposta do Relay: onde o anexo ficou na sandbox.
type uploadedFile struct {
	Path string `json:"path"`
}
