package api

import (
	"errors"
	"net/http"

	cp "remote-agents/internal/controlplane"
)

type (
	priceBody struct {
		cp.Price
		// ConfirmCurrency aceita que os orçamentos passem a valer na moeda nova, com
		// os mesmos números.
		ConfirmCurrency bool `json:"confirmCurrency,omitempty"`
	}
	teamBudgetBody struct {
		// Amount é a verba do mês, em milionésimos da moeda.
		Amount *int64 `json:"amount,omitempty"`
		// Block impede novas sandboxes ao atingir a verba.
		Block *bool `json:"block,omitempty"`
		// Running é quantas sandboxes o time pode ter ligadas ao mesmo tempo; 0 tira
		// o limite.
		Running *int `json:"running,omitempty"`
	}
)

func (s *Server) budgetRoutes(mux *http.ServeMux) {
	scopes := []cp.Scope{cp.UsageRead}
	const money = "Os valores são inteiros em milionésimos da moeda: 1500000 é 1,50."
	s.routes(
		mux,
		route{
			pattern: "GET /api/v1/budgets", summary: "Mostra o preço do recurso reservado e o orçamento do mês de cada time", note: money,
			handler: s.handleBudgets, scopes: scopes, action: cp.ReadUsage, out: cp.Budgets{},
		},
		route{
			pattern: "PUT /api/v1/budgets/price", summary: "Troca o preço da vCPU·h e do GB·h",
			note:    money + " Vale também para o que já foi usado. Se a moeda muda e há orçamentos, responde 409 `currency_change` até vir `confirmCurrency`.",
			handler: s.handleSetPrice, action: cp.ManageBudgets, body: priceBody{}, needs: []string{"currency", "cpuHour", "gbHour", "timeZone"},
		},
		route{
			pattern: "DELETE /api/v1/budgets/price", summary: "Remove o preço", note: "O custo some, os avisos param e nenhum orçamento impede nada. Os orçamentos ficam guardados.",
			handler: s.handleDeletePrice, action: cp.ManageBudgets,
		},
		route{
			pattern: "GET /api/v1/teams/{id}/budget", summary: "Mostra o orçamento do mês e o limite de ligadas de um time", note: money + " Para o maintainer do time, administradores e auditores.",
			handler: s.handleTeamBudget, scopes: scopes, out: cp.MonthBudget{},
		},
		route{
			pattern: "PUT /api/v1/teams/{id}/budget", summary: "Troca o orçamento mensal e o limite de ligadas de um time",
			note:    money + " Campo ausente fica como está. `amount` exige um preço, e `block`, um orçamento. Nada do que está ligado é interrompido.",
			handler: s.handleSetTeamBudget, body: teamBudgetBody{},
		},
		route{pattern: "DELETE /api/v1/teams/{id}/budget", summary: "Deixa o time sem orçamento", note: "O limite de ligadas fica.", handler: s.handleDeleteTeamBudget},
		route{
			pattern: "GET /api/v1/sandboxes/{id}/cost", summary: "Diz ao dono quanto a sandbox custou até agora", note: money + " Sem um preço definido, vem vazio.",
			handler: s.handleSandboxCost, scopes: scopes, out: cp.SandboxCost{},
		},
	)
}

func (s *Server) handleBudgets(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.svc.Budgets(r.Context(), UserFrom(r)))
}

func (s *Server) handleSetPrice(w http.ResponseWriter, r *http.Request) {
	var req priceBody
	if !DecodeJSON(w, r, &req) {
		return
	}
	err := s.svc.SetPrice(r.Context(), UserFrom(r), req.Price, req.ConfirmCurrency)
	if _, ok := errors.AsType[*cp.CurrencyChangeError](err); ok {
		err = &apiError{status: http.StatusConflict, code: "currency_change", message: err.Error()}
	}
	respondEmpty(w, err)
}

func (s *Server) handleDeletePrice(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.svc.DeletePrice(r.Context(), UserFrom(r)))
}

func (s *Server) handleTeamBudget(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.svc.TeamBudget(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleSetTeamBudget(w http.ResponseWriter, r *http.Request) {
	var req teamBudgetBody
	if !DecodeJSON(w, r, &req) {
		return
	}
	respondEmpty(w, s.svc.SetTeamBudget(r.Context(), UserFrom(r), r.PathValue("id"), cp.TeamBudgetChange(req)))
}

func (s *Server) handleDeleteTeamBudget(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, s.svc.DeleteTeamBudget(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleSandboxCost(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.svc.SandboxCost(r.Context(), UserFrom(r), r.PathValue("id")))
}
