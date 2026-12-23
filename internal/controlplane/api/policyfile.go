package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/policyfile"
	"remote-agents/internal/controlplane/teams"
)

// maxPolicyBody deixa caber o maior arquivo com as aspas e quebras de linha
// escapadas; o tamanho do arquivo é conferido por quem o lê.
const maxPolicyBody = 2*policyfile.MaxSize + 4<<10

// policyFileRoutes trocam as regras de segurança por arquivo. Como as outras que mudam
// regras, não atendem tokens de API.
func (s *Server) policyFileRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{
			pattern: "GET /api/v1/organization/policy-file", summary: "Exporta as regras de segurança num arquivo", handler: s.handleExportPolicy, action: cp.ManageOrganization,
			query: []param{{name: "profile", about: "Em vez das regras da organização, as de um perfil pronto: standard ou restricted"}},
			note:  "Não leva o que depende da instalação: rede, repositórios, destinos dos webhooks, tempos e limites e formas de entrar.",
			out:   policyfile.Document{},
		},
		route{
			pattern: "POST /api/v1/organization/policy-file/compare", summary: "Diz o que um arquivo ou perfil mudaria, sem mudar", handler: s.handleComparePolicy, action: cp.ManageOrganization,
			body: teams.PolicySource{}, status: http.StatusOK, out: policyfile.Comparison{},
		},
		route{
			pattern: "POST /api/v1/organization/policy-file/apply", summary: "Aplica um arquivo ou perfil, todo ou nada", handler: s.handleApplyPolicy, action: cp.ManageOrganization,
			note: "Responde 409 se as regras mudaram depois da comparação que deu a `revision`.",
			body: policyApplication{}, needs: []string{"revision"}, status: http.StatusOK, out: policyfile.Comparison{},
		},
	)
}

// policyApplication é o que se compara, com a revisão da comparação.
type policyApplication struct {
	teams.PolicySource
	Revision string `json:"revision"`
}

func (s *Server) handleExportPolicy(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.teams.ExportPolicy(r.Context(), UserFrom(r), r.URL.Query().Get("profile")))
}

func (s *Server) handleComparePolicy(w http.ResponseWriter, r *http.Request) {
	var req teams.PolicySource
	if decodeLimited(w, r, &req, maxPolicyBody) {
		respond(w, http.StatusOK)(s.teams.ComparePolicy(r.Context(), UserFrom(r), req))
	}
}

func (s *Server) handleApplyPolicy(w http.ResponseWriter, r *http.Request) {
	var req policyApplication
	if decodeLimited(w, r, &req, maxPolicyBody) {
		respond(w, http.StatusOK)(s.teams.ApplyPolicy(r.Context(), UserFrom(r), req.PolicySource, req.Revision))
	}
}
