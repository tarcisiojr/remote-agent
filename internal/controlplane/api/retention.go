package api

import (
	"net/http"

	cp "remote-agents/internal/controlplane"
)

// retentionRoutes expõe a quem administra por quanto tempo os registros ficam.
// Nenhuma aceita token de API: apagar registros sem volta pede alguém na tela.
func (s *Server) retentionRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{pattern: "GET /api/v1/retention", summary: "Mostra por quanto tempo os registros ficam guardados", handler: s.handleRetention, action: cp.ManageRetention, out: cp.RetentionView{}},
		route{
			pattern: "POST /api/v1/retention/preview", summary: "Conta o que novos prazos apagariam", handler: s.handlePreviewRetention, action: cp.ManageRetention,
			note: "Não muda nada. " + daysNote, body: retentionDays{}, needs: retentionFields, status: http.StatusOK, out: cp.RetentionEffect{},
		},
		route{
			pattern: "PUT /api/v1/retention", summary: "Muda por quanto tempo os registros ficam guardados", handler: s.handleSetRetention, action: cp.ManageRetention,
			note: daysNote + " Diminuir um prazo apaga registros sem volta e só vale com `confirm`. `revision` é a que veio na leitura.",
			body: retentionRequest{}, needs: append([]string{"revision"}, retentionFields...),
		},
	)
}

const daysNote = "Os prazos são em dias, e 0 guarda sempre."

var retentionFields = []string{"auditDays", "taskDays", "usageDays"}

// retentionDays usa ponteiros para o campo que faltou não virar "para sempre".
type retentionDays struct {
	AuditDays *int `json:"auditDays"`
	TaskDays  *int `json:"taskDays"`
	UsageDays *int `json:"usageDays"`
}

type retentionRequest struct {
	retentionDays
	Revision *int64 `json:"revision"`
	Confirm  bool   `json:"confirm,omitempty"`
}

// read devolve os prazos do pedido, se vieram todos.
func (d retentionDays) read(w http.ResponseWriter) (cp.DataRetention, bool) {
	if d.AuditDays == nil || d.TaskDays == nil || d.UsageDays == nil {
		writeError(w, http.StatusUnprocessableEntity, "validation_failed", "informe auditDays, taskDays e usageDays")
		return cp.DataRetention{}, false
	}
	return cp.DataRetention{AuditDays: *d.AuditDays, TaskDays: *d.TaskDays, UsageDays: *d.UsageDays}, true
}

func (s *Server) handleRetention(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(s.svc.Retention(r.Context(), UserFrom(r)))
}

func (s *Server) handlePreviewRetention(w http.ResponseWriter, r *http.Request) {
	var req retentionDays
	if !DecodeJSON(w, r, &req) {
		return
	}
	if next, ok := req.read(w); ok {
		respond(w, http.StatusOK)(s.svc.PreviewRetention(r.Context(), UserFrom(r), next))
	}
}

func (s *Server) handleSetRetention(w http.ResponseWriter, r *http.Request) {
	var req retentionRequest
	if !DecodeJSON(w, r, &req) {
		return
	}
	next, ok := req.read(w)
	if !ok {
		return
	}
	if req.Revision == nil {
		writeError(w, http.StatusUnprocessableEntity, "validation_failed", "informe em revision a que veio na leitura")
		return
	}
	next.Revision = *req.Revision
	if err := s.svc.SetRetention(r.Context(), UserFrom(r), next, req.Confirm); err != nil {
		writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
