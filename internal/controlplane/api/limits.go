package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
)

// limitRoutes expõe ao administrador os tempos e limites da plataforma e, a quem
// a usa, a política que resulta deles.
func (s *Server) limitRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{pattern: "GET /api/v1/limits", summary: "Mostra os tempos e limites", handler: s.handleLimits, action: cp.ManageLimits, out: limitsView{}},
		route{
			pattern: "POST /api/v1/limits/preview", summary: "Diz o efeito dos limites antes de salvá-los", handler: s.handlePreviewLimits, action: cp.ManageLimits,
			body: cp.Limits{}, status: http.StatusOK, out: cp.LimitsEffect{},
		},
		route{
			pattern: "GET /api/v1/policy", summary: "Mostra a política em vigor, com a origem de cada valor", handler: s.handlePolicy,
			query: []param{{name: "teamId", about: "Time de que se quer a política; sem ele, a dos recursos pessoais"}}, out: cp.PolicyView{},
		},
		route{
			pattern: "GET /api/v1/policy/docker", summary: "Conta as sandboxes com Docker, que o mantêm se a regra o proibir", handler: s.handleDockerInUse, action: cp.ManageOrganization,
			query: []param{{name: "teamId", about: "Só as deste time; sem ele, todas"}}, out: cp.DockerUse{},
		},
		route{pattern: "PUT /api/v1/limits", summary: "Troca os tempos e limites", note: "Campo ausente fica como está.", handler: s.handleSetLimits, action: cp.ManageLimits, body: cp.Limits{}},
		route{pattern: "DELETE /api/v1/limits", summary: "Volta aos limites da instalação", handler: s.handleResetLimits, action: cp.ManageLimits},
	)
}

type limitsView struct {
	Limits   cp.Limits `json:"limits"`
	Defaults cp.Limits `json:"defaults"`
	Usage    cp.Usage  `json:"usage"`
}

func (s *Server) handleLimits(w http.ResponseWriter, r *http.Request) {
	limits, err := s.svc.Limits(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return
	}
	usage, err := s.svc.LimitsUsage(r.Context(), UserFrom(r))
	respond(w, http.StatusOK)(limitsView{limits, s.svc.DefaultLimits(), usage}, err)
}

func (s *Server) handlePreviewLimits(w http.ResponseWriter, r *http.Request) {
	if l, ok := s.limitsBody(w, r); ok {
		respond(w, http.StatusOK)(s.svc.PreviewLimits(r.Context(), UserFrom(r), l))
	}
}

// limitsBody lê os limites do pedido. O que ele não diz fica como está: um
// cliente de antes de um campo não pode zerá-lo, e zero às vezes proíbe.
func (s *Server) limitsBody(w http.ResponseWriter, r *http.Request) (cp.Limits, bool) {
	l, err := s.svc.Limits(r.Context())
	if err != nil {
		writeDomainError(w, err)
		return l, false
	}
	sizes := l.Sizes
	l.Sizes = nil // o JSON reaproveitaria os itens de agora nos novos
	if !DecodeJSON(w, r, &l) {
		return l, false
	}
	if l.Sizes == nil {
		l.Sizes = sizes
	}
	return l, true
}

func (s *Server) handlePolicy(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.svc.ViewPolicy(r.Context(), UserFrom(r), r.URL.Query().Get("teamId")))
}

func (s *Server) handleDockerInUse(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.svc.DockerInUse(r.Context(), UserFrom(r), r.URL.Query().Get("teamId")))
}

func (s *Server) handleSetLimits(w http.ResponseWriter, r *http.Request) {
	if l, ok := s.limitsBody(w, r); ok {
		s.setLimits(w, r, &l)
	}
}

func (s *Server) handleResetLimits(w http.ResponseWriter, r *http.Request) { s.setLimits(w, r, nil) }

func (s *Server) setLimits(w http.ResponseWriter, r *http.Request, l *cp.Limits) {
	if err := s.svc.SetLimits(r.Context(), UserFrom(r), l); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
