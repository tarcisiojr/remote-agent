package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/sharing"
)

// handoffRoutes expõe passar um trabalho adiante. Nenhuma aceita token de API: quem
// oferece e quem recebe é uma pessoa no navegador.
func (s *Server) handoffRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{
			pattern: "GET /api/v1/sandboxes/{id}/handoff", summary: "Mostra se o trabalho pode ser passado adiante e a oferta que espera", handler: s.handleHandoff,
			note: "Só para quem é dono da sandbox. `blocked` diz por que esta não pode; `offer` só vem com uma oferta em vigor.", out: sharing.HandoffOverview{},
		},
		route{
			pattern: "POST /api/v1/sandboxes/{id}/handoff", summary: "Oferece o trabalho da sandbox a outra pessoa", handler: s.handleOfferHandoff,
			note: "Vão o repositório, o branch e o resumo; nada do disco, das contas nem das variáveis. A sandbox precisa estar ligada. `branch` e `commit` são os que `GET /changes` mostrou em `branch` e `sent`: se mudaram, 409 com `branch_changed`. Branch que o servidor de código não tem é `branch_not_sent`; trabalho que só existe na sandbox é `unsent_work`, até vir `leaveUnsent`; e outra oferta em vigor, `handoff_pending`. A oferta vence em 7 dias.",
			body: sharing.HandoffRequest{}, needs: []string{"email", "branch", "commit", "summary"}, status: http.StatusCreated, out: sharing.Offer{},
		},
		route{pattern: "DELETE /api/v1/sandboxes/{id}/handoff", summary: "Cancela a oferta que espera resposta", handler: s.handleCancelHandoff},
		route{pattern: "GET /api/v1/handoffs", summary: "Lista os trabalhos que outras pessoas querem passar para você", handler: s.handleReceivedHandoffs, list: &handoffList, out: sharing.ReceivedHandoff{}},
		route{
			pattern: "POST /api/v1/handoffs/{id}/accept", summary: "Aceita o trabalho e cria uma sandbox sua no branch dele", handler: s.handleAcceptHandoff,
			note: "A sandbox nasce com as suas contas, as suas variáveis e os seus limites, e não dá acesso à de quem passou. O repositório e o branch vêm da oferta. Uma recusa, como a do limite de sandboxes, mantém a oferta; 404 é a que não vale mais. Responde antes de ela ficar pronta, como em criar.",
			body: sharing.HandoffAcceptance{}, status: http.StatusAccepted, out: cp.Sandbox{},
		},
		route{pattern: "POST /api/v1/handoffs/{id}/refuse", summary: "Recusa o trabalho", handler: s.handleRefuseHandoff},
		route{
			pattern: "GET /api/v1/sandboxes/{id}/brief", summary: "Mostra o resumo com que a sandbox nasceu", handler: s.handleBrief,
			note: "Só para quem é dono dela; 404 se ela não veio de um trabalho recebido.", out: cp.SandboxBrief{},
		},
	)
}

func (s *Server) handleHandoff(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.sharing.Handoff(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleOfferHandoff(w http.ResponseWriter, r *http.Request) {
	var req sharing.HandoffRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	respond(w, http.StatusCreated)(s.sharing.OfferHandoff(r.Context(), UserFrom(r), r.PathValue("id"), req))
}

func (s *Server) handleCancelHandoff(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.sharing.CancelHandoff(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleReceivedHandoffs(w http.ResponseWriter, r *http.Request) {
	list, err := s.sharing.ReceivedHandoffs(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, handoffList, list)
}

func (s *Server) handleAcceptHandoff(w http.ResponseWriter, r *http.Request) {
	var req sharing.HandoffAcceptance
	if !DecodeJSON(w, r, &req) {
		return
	}
	sb, err := s.sharing.AcceptHandoff(r.Context(), UserFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeCreated(w, http.StatusAccepted, "/api/v1/sandboxes/"+sb.ID, sb)
}

func (s *Server) handleRefuseHandoff(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.sharing.RefuseHandoff(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleBrief(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.svc.Brief(r.Context(), UserFrom(r), r.PathValue("id")))
}
