package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/splits"
)

// splitRoutes expõe as tarefas divididas. Nenhuma aceita token de API: é a pessoa, no
// navegador, quem confirma que agentes trabalhem com a conta dela.
func (s *Server) splitRoutes(mux *http.ServeMux) {
	const part = "/api/v1/splits/{id}/parts/{part}"
	s.routes(mux,
		route{pattern: "GET /api/v1/splits", summary: "Lista as suas tarefas divididas", handler: s.handleSplits, list: &splitList, out: splits.View{}},
		route{
			pattern: "POST /api/v1/splits", summary: "Divide uma tarefa entre agentes e começa", handler: s.handleCreateSplit,
			note: "Cada parte ganha uma sandbox e um branch. Com `sandboxId`, o repositório, a conta, o time, o blueprint e o tamanho são os daquela sandbox, e os do pedido são ignorados. As partes contam nos limites e no orçamento, e esperam vaga.",
			body: splits.Request{}, needs: []string{"title", "parts"}, status: http.StatusAccepted, out: splits.View{},
		},
		route{
			pattern: "GET /api/v1/splits/room", summary: "Diz se uma tarefa dividida cabe agora nas suas sandboxes", handler: s.handleSplitRoom,
			note:  "Conta as que você tem e as que as outras tarefas divididas ainda vão criar.",
			query: []param{{name: "parts", about: "Quantas partes", required: true}, {name: "separate", about: "`true` para um MR por parte, sem a etapa final"}},
			out:   cp.SplitRoom{},
		},
		route{pattern: "GET /api/v1/splits/{id}", summary: "Mostra uma tarefa dividida, com o gasto dela", handler: s.handleSplit, out: splits.View{}},
		route{
			pattern: "POST /api/v1/splits/{id}/confirm", summary: "Confirma a divisão que um agente propôs", handler: s.handleConfirmSplit,
			note: "Vale o que vem no pedido, e não o que o agente escreveu. Sem `base`, as partes saem do branch padrão do repositório. O repositório, a conta, o time, o blueprint e o tamanho são os da sandbox de origem.",
			body: splits.Request{}, needs: []string{"title", "parts"}, status: http.StatusAccepted, out: splits.View{},
		},
		route{pattern: "POST /api/v1/splits/{id}/continue", summary: "Continua a tarefa dividida que voltou de um backup", handler: s.splitAction((*splits.Service).Continue)},
		route{
			pattern: "POST /api/v1/splits/{id}/cancel", summary: "Cancela a tarefa e todas as partes", handler: s.splitAction((*splits.Service).Cancel),
			note: "As sandboxes são suspensas, também a que ainda está nascendo. O trabalho fica nelas.",
		},
		route{
			pattern: "POST /api/v1/splits/{id}/separate", summary: "Fica com um MR por parte, sem a etapa que as junta", handler: s.handleSeparateSplit,
			note: "Abre, como rascunho e identificado como trabalho de agente a pedido da pessoa, o MR das partes prontas que ainda não têm um. Repetir abre só os que faltaram. `leftOut` traz os branches cuja sandbox foi apagada, que a plataforma não abre.", out: splits.View{},
		},
		route{pattern: "DELETE /api/v1/splits/{id}", summary: "Apaga o registro de uma tarefa dividida que terminou", handler: s.splitAction((*splits.Service).Delete), note: "As sandboxes das partes ficam."},
		route{
			pattern: "POST " + part + "/retry", summary: "Refaz uma parte do começo", handler: s.partAction((*splits.Service).Retry),
			note: "Apaga a sandbox da tentativa anterior; o branch dela fica no servidor, e a nova publica em outro. `join` é a etapa que junta as partes.",
		},
		route{pattern: "POST " + part + "/skip", summary: "Segue sem uma parte", handler: s.partAction((*splits.Service).Skip)},
		route{
			pattern: "POST " + part + "/finish", summary: "Dá uma parte por concluída", handler: s.partAction((*splits.Service).Finish),
			note: "Para o agente que não avisa sozinho, ou para a parte que falhou e a pessoa terminou à mão. A sandbox precisa estar ligada, com o branch da parte enviado.",
		},
	)
}

func (s *Server) handleSplits(w http.ResponseWriter, r *http.Request) {
	list, err := s.splits.List(r.Context(), UserFrom(r))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeList(w, r, splitList, list)
}

func (s *Server) handleSplit(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.splits.View(r.Context(), UserFrom(r), r.PathValue("id")))
}

func (s *Server) handleSplitRoom(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	parts, err := strconv.Atoi(q.Get("parts"))
	if err != nil {
		writeDomainError(w, fmt.Errorf("%w: diga quantas partes", cp.ErrInvalidInput))
		return
	}
	respond(w, http.StatusOK)(s.splits.Room(r.Context(), UserFrom(r), parts, q.Get("separate") == "true"))
}

func (s *Server) handleCreateSplit(w http.ResponseWriter, r *http.Request) {
	var req splits.Request
	if !DecodeJSON(w, r, &req) {
		return
	}
	v, err := s.splits.Create(r.Context(), UserFrom(r), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeCreated(w, http.StatusAccepted, "/api/v1/splits/"+v.ID, v)
}

func (s *Server) handleConfirmSplit(w http.ResponseWriter, r *http.Request) {
	var req splits.Request
	if !DecodeJSON(w, r, &req) {
		return
	}
	respond(w, http.StatusAccepted)(s.splits.Confirm(r.Context(), UserFrom(r), r.PathValue("id"), req))
}

func (s *Server) handleSeparateSplit(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.splits.KeepSeparate(r.Context(), UserFrom(r), r.PathValue("id")))
}

// splitAction atende o que se faz com a divisão inteira.
func (s *Server) splitAction(do func(*splits.Service, context.Context, cp.User, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		respondEmpty(w, do(s.splits, r.Context(), UserFrom(r), r.PathValue("id")))
	}
}

// partAction atende o que se faz com uma parte.
func (s *Server) partAction(do func(*splits.Service, context.Context, cp.User, string, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		respondEmpty(w, do(s.splits, r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("part")))
	}
}
