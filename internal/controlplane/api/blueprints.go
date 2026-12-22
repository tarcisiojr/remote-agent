package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/blueprints"
)

// blueprintRoutes expõe os blueprints e as propostas dos agentes. Aprovar uma
// proposta é decisão de gente: um token não aprova o que um agente pediu.
func (s *Server) blueprintRoutes(mux *http.ServeMux) {
	read, write := []cp.Scope{cp.BlueprintsRead}, []cp.Scope{cp.BlueprintsWrite}
	s.routes(mux,
		route{pattern: "GET /api/v1/blueprints", summary: "Lista os blueprints", handler: s.handleBlueprints, scopes: read, list: &blueprintList, out: blueprintView{}},
		route{pattern: "GET /api/v1/blueprints/{id}", summary: "Mostra um blueprint com os arquivos dele", handler: s.handleBlueprintDetail, scopes: read, out: blueprintDetail{}},
		route{
			pattern: "PUT /api/v1/blueprints/{id}", summary: "Salva uma versão do blueprint", handler: s.handleUpdateBlueprint, scopes: write,
			note: "Com Dockerfile, responde antes de a imagem ficar pronta: o andamento vem em `versions`, no blueprint.",
			body: blueprints.UpdateRequest{}, needs: []string{"devcontainer"}, status: http.StatusAccepted, out: savedVersion{},
		},
		route{pattern: "DELETE /api/v1/blueprints/{id}", summary: "Apaga um blueprint salvo", handler: s.handleDeleteBlueprint, scopes: write},
		route{pattern: "POST /api/v1/blueprints/{id}/duplicate", summary: "Duplica um blueprint", handler: s.handleDuplicateBlueprint, scopes: write, status: http.StatusCreated, out: cp.Blueprint{}},
		route{pattern: "DELETE /api/v1/blueprints/{id}/versions", summary: "Volta ao blueprint original", handler: s.handleRestoreBlueprint, scopes: write},
		route{pattern: "GET /api/v1/blueprint-proposals", summary: "Lista as propostas de blueprint dos agentes", handler: s.handleListProposals, scopes: read, list: &proposalList, out: cp.BlueprintProposal{}},
		route{pattern: "POST /api/v1/blueprint-proposals/{id}/approve", summary: "Aprova uma proposta", handler: s.handleApproveProposal, status: http.StatusCreated, out: cp.Blueprint{}},
		route{pattern: "DELETE /api/v1/blueprint-proposals/{id}", summary: "Recusa uma proposta", handler: s.handleRejectProposal},
	)
}

type blueprintDetail struct {
	blueprints.Detail
	Can []cp.Action `json:"can"`
}

// savedVersion é a versão criada por uma edição, com o que foi ignorado nela.
type savedVersion struct {
	Version  cp.BlueprintVersion `json:"version"`
	Warnings []string            `json:"warnings"`
}

func (s *Server) handleBlueprintDetail(w http.ResponseWriter, r *http.Request) {
	detail, err := s.blueprints.Detail(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, blueprintDetail{detail, cp.Allowed(UserFrom(r), "blueprint:", detail.Resource())})
}

// handleUpdateBlueprint salva uma versão. Com Dockerfile, responde antes de a
// imagem ficar pronta: o andamento vem no detalhe do blueprint.
func (s *Server) handleUpdateBlueprint(w http.ResponseWriter, r *http.Request) {
	var req blueprints.UpdateRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	version, warnings, err := s.blueprints.Update(r.Context(), UserFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	if warnings == nil {
		warnings = []string{}
	}
	writeJSON(w, http.StatusAccepted, savedVersion{version, warnings})
}

func (s *Server) handleDuplicateBlueprint(w http.ResponseWriter, r *http.Request) {
	bp, err := s.blueprints.Duplicate(r.Context(), UserFrom(r), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeCreated(w, http.StatusCreated, "/api/v1/blueprints/"+bp.ID, bp)
}

func (s *Server) handleRestoreBlueprint(w http.ResponseWriter, r *http.Request) {
	if err := s.blueprints.Restore(r.Context(), UserFrom(r), r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
