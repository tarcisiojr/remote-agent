package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
)

// upkeepRoutes expõe a manutenção dos blueprints. Um token só lê: ligar, testar e emprestar
// a conta de código ficam com quem está no navegador.
func (s *Server) upkeepRoutes(mux *http.ServeMux) {
	read := []cp.Scope{cp.BlueprintsRead}
	s.routes(mux,
		route{pattern: "GET /api/v1/blueprints/{id}/upkeep", summary: "Mostra a manutenção de um blueprint", handler: s.handleUpkeep, scopes: read, out: blueprints.Upkeep{}},
		route{
			pattern: "PUT /api/v1/blueprints/{id}/upkeep", summary: "Muda a manutenção de um blueprint", handler: s.handleSetUpkeep,
			note: "O repositório é lido só com uma conta de código de quem pede. Se outra pessoa já empresta a dela, `assume` troca a responsável.",
			body: blueprints.UpkeepRequest{}, needs: []string{"test"}, out: blueprints.Upkeep{},
		},
		route{
			pattern: "GET /api/v1/blueprints/{id}/workspace", summary: "Mede o workspace salvo num blueprint", handler: s.handleSavedWorkspace, out: blueprints.SavedWorkspace{},
			note: "Para quem edita o blueprint. A primeira medida pode demorar.",
		},
		route{
			pattern: "GET /api/v1/blueprints/{id}/runs", summary: "Lista as últimas rodadas da manutenção", handler: s.handleRuns, scopes: read, list: &runList, out: cp.BlueprintRun{},
			note: "As 20 últimas, sem a saída.",
		},
		route{
			pattern: "GET /api/v1/blueprints/{id}/runs/{run}", summary: "Mostra uma rodada da manutenção", handler: s.handleRun, scopes: read, out: cp.BlueprintRun{},
			note: "A saída (`log`) só vem para quem edita o blueprint.",
		},
		route{
			pattern: "POST /api/v1/blueprints/{id}/runs", summary: "Pede uma rodada da manutenção agora", handler: s.handleStartRun,
			note: "Usa a conta e uma vaga de quem pede.", body: blueprints.RunRequest{}, needs: []string{"kind"}, status: http.StatusAccepted, out: cp.BlueprintRun{},
		},
		route{
			pattern: "DELETE /api/v1/blueprints/{id}/runs/{run}", summary: "Cancela a rodada em curso", handler: s.handleCancelRun,
			note: "A versão dela não passa a valer.",
		},
	)
}

func (s *Server) handleUpkeep(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.blueprints.Upkeep(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleSetUpkeep(w http.ResponseWriter, r *http.Request) {
	var req blueprints.UpkeepRequest
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusOK)(s.blueprints.SetUpkeep(r.Context(), UserFrom(r), r.PathValue("id"), req))
	}
}

func (s *Server) handleSavedWorkspace(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.blueprints.SavedWorkspace(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	list, err := s.blueprints.Runs(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, runList, list)
}

func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.blueprints.Run(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("run")))
}

func (s *Server) handleStartRun(w http.ResponseWriter, r *http.Request) {
	var req blueprints.RunRequest
	if DecodeJSON(w, r, &req) {
		respond(w, http.StatusAccepted)(s.blueprints.StartRun(r.Context(), UserFrom(r), r.PathValue("id"), req))
	}
}

func (s *Server) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	if err := s.blueprints.CancelRun(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("run")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
