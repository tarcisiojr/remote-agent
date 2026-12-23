package api

import (
	"bytes"
	"net/http"
	"strconv"
	"time"

	cp "remote-agents/internal/controlplane"
)

const paramFormat = "format"

// auditFileTypes são os formatos do arquivo da auditoria.
var auditFileTypes = map[cp.AuditFormat]string{cp.AuditJSONL: "application/x-ndjson", cp.AuditCSV: "text/csv; charset=utf-8"}

func (s *Server) auditRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{
			pattern: "GET /api/v1/audit", summary: "Lista a auditoria", handler: s.handleAudit,
			scopes: []cp.Scope{cp.AuditRead}, action: cp.ReadAudit, list: &auditList, out: cp.AuditEntry{},
		},
		route{
			pattern: "GET /api/v1/audit/export", summary: "Baixa a auditoria num arquivo", handler: s.handleExportAudit,
			note: "Do registro mais antigo para o mais novo, com os mesmos filtros da lista. Em `jsonl`, cada linha é o evento `audit.recorded` que um webhook receberia, com o mesmo `id`. " +
				"Uma falha no meio corta a conexão: um arquivo que terminou de baixar está completo. Cada exportação fica na auditoria.",
			scopes: []cp.Scope{cp.AuditExport}, action: cp.ExportAudit, media: "application/x-ndjson",
			query: []param{{name: paramFormat, about: "`jsonl` ou `csv`", required: true}}, filters: &auditList,
		},
	)
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	writePage(w, r, auditList,
		func(q cp.PageQuery) ([]cp.AuditEntry, error) { return s.svc.PageAudit(r.Context(), UserFrom(r), q) },
		func(e cp.AuditEntry) cp.Position { return cp.Position{At: e.At, ID: e.ID} })
}

func (s *Server) handleExportAudit(w http.ResponseWriter, r *http.Request) {
	format, filters, err := auditExportRequest(r)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	started := false
	err = s.svc.ExportAudit(r.Context(), UserFrom(r), format, filters, func(page []cp.ExportedAudit) error {
		var out bytes.Buffer
		if !started {
			started = true
			w.Header().Set("Content-Type", auditFileTypes[format])
			w.Header().Set("Content-Disposition", `attachment; filename="auditoria_`+time.Now().UTC().Format("2006-01-02T150405Z")+"."+string(format)+`"`)
			w.Header().Set("Cache-Control", "no-store")
			if format == cp.AuditCSV {
				writeCSV(&out, auditColumns)
			}
		}
		for _, e := range page {
			if format == cp.AuditCSV {
				writeCSV(&out, auditCells(e))
			} else {
				out.Write(e.Raw)
				out.WriteByte('\n')
			}
		}
		_, err := w.Write(out.Bytes())
		return err
	})
	switch {
	case err == nil:
	case started:
		// O status já saiu. Cortar a conexão é o único jeito de quem baixa saber que o
		// arquivo não está completo.
		s.log.WarnContext(r.Context(), "a exportação da auditoria parou no meio", "erro", err)
		panic(http.ErrAbortHandler)
	default:
		writeDomainError(w, err)
	}
}

// auditExportRequest lê o formato e os filtros, que são os da lista.
func auditExportRequest(r *http.Request) (cp.AuditFormat, []cp.Filter, error) {
	values := r.URL.Query()
	formats := values[paramFormat]
	if len(formats) != 1 || auditFileTypes[cp.AuditFormat(formats[0])] == "" {
		return "", nil, queryError(paramFormat, "use format=jsonl ou format=csv")
	}
	for name := range values {
		if len(name) > 0 && name[0] == '_' {
			return "", nil, queryError(name, "o arquivo traz tudo, do mais antigo para o mais novo; use só os filtros")
		}
	}
	values.Del(paramFormat)
	list := *r.URL
	list.RawQuery = values.Encode()
	req, err := parseList(&http.Request{URL: &list}, auditList)
	return cp.AuditFormat(formats[0]), req.filters, err
}

// auditColumns não mudam de ordem nem de sentido na mesma versão; uma nova entra no
// fim.
var auditColumns = []string{"version", "id", "timestamp", "entry_id", "action", "actor_id", "actor_name", "token_id", "token_name", "target", "detail", "detail_hidden"}

func auditCells(e cp.ExportedAudit) []string {
	var token cp.AuditToken
	if e.Entry.Token != nil {
		token = *e.Entry.Token
	}
	return []string{
		strconv.Itoa(e.Version), e.ID, e.Timestamp.Format(time.RFC3339Nano), e.Entry.ID, plainCell(e.Entry.Action), plainCell(e.Entry.Actor.ID), plainCell(e.Entry.Actor.Name),
		plainCell(token.ID), plainCell(token.Name), plainCell(e.Entry.Target), plainCell(e.Entry.Detail), strconv.FormatBool(e.Entry.DetailHidden),
	}
}
