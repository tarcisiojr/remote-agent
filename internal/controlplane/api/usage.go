package api

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	cp "remote-agents/internal/controlplane"
)

// usageParams são os da consulta de uso; os mesmos valem para o arquivo.
var usageParams = []param{
	{name: "scope", about: "`me` (padrão), `team` ou `organization`"},
	{name: "teamId", about: "O time, com `scope=team`"},
	{name: "from", about: "Primeiro dia, como `2026-01-31`. Sem ele, 30 dias até `to`"},
	{name: "to", about: "Último dia, incluído. Sem ele, hoje. O período tem até " + strconv.Itoa(cp.UsageMaxDays) + " dias"},
	{name: "timeZone", about: "Fuso em que os dias começam, como `America/Sao_Paulo`. Sem ele, `UTC`"},
}

func (s *Server) usageRoutes(mux *http.ServeMux) {
	scopes := []cp.Scope{cp.UsageRead}
	const note = "O próprio uso é de cada pessoa; o de um time, de quem é maintainer dele; o da organização e o de qualquer time, de administradores e auditores. Traz totais, nunca nomes de pessoas. Com um preço definido, traz também o custo estimado, em milionésimos da moeda."
	s.routes(
		mux,
		route{pattern: "GET /api/v1/usage", summary: "Mostra o uso num período", note: note, handler: s.handleUsage, scopes: scopes, query: usageParams, out: cp.UsageView{}},
		route{pattern: "GET /api/v1/usage/export", summary: "Baixa o uso num período em CSV", note: note + " Uma linha por time. Baixar o de um time ou o da organização fica na auditoria.", handler: s.handleUsageExport, scopes: scopes, query: usageParams, media: "text/csv"},
	)
}

func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	req, err := usageRequest(r)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	view, err := s.svc.Usage(r.Context(), UserFrom(r), req)
	respond(w, http.StatusOK)(view, usageError(err))
}

func (s *Server) handleUsageExport(w http.ResponseWriter, r *http.Request) {
	req, err := usageRequest(r)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	view, err := s.svc.ExportUsage(r.Context(), UserFrom(r), req)
	if err != nil {
		writeDomainError(w, usageError(err))
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	// As datas já foram conferidas: o nome do arquivo não leva texto de ninguém.
	w.Header().Set("Content-Disposition", `attachment; filename="uso_`+view.From+"_"+view.To+`.csv"`)
	_, _ = w.Write(usageCSV(view))
}

// usageRequest lê os parâmetros. O desconhecido, o repetido e o vazio são
// recusados: ignorá-los responderia outra coisa sem avisar.
func usageRequest(r *http.Request) (cp.UsageRequest, error) {
	values := r.URL.Query()
	for name, list := range values {
		switch {
		case !slices.ContainsFunc(usageParams, func(p param) bool { return p.name == name }):
			return cp.UsageRequest{}, queryError(name, "parâmetro desconhecido")
		case len(list) > 1:
			return cp.UsageRequest{}, queryError(name, "informe "+name+" uma vez só")
		case list[0] == "":
			return cp.UsageRequest{}, queryError(name, "informe um valor, ou tire "+name)
		}
	}
	return cp.UsageRequest{
		Scope: values.Get("scope"), TeamID: values.Get("teamId"), From: values.Get("from"), To: values.Get("to"), TimeZone: values.Get("timeZone"),
	}, nil
}

func usageError(err error) error {
	if bad, ok := errors.AsType[*cp.UsageParamError](err); ok {
		return queryError(bad.Param, bad.Message)
	}
	return err
}

var usageColumns = []string{
	"grupo", "de", "ate", "fuso", "pessoas_ativas", "sessoes", "sessoes_acompanhadas", "sessoes_autonomas",
	"tarefas", "tarefas_concluidas", "tarefas_com_falha", "tarefas_paradas", "tarefas_em_andamento",
	"horas_ligada", "horas_pessoas", "horas_tarefas", "horas_reservas", "vcpu_horas", "gb_horas",
}

// usageCSV é uma linha por time, ou uma só no próprio uso e no de um time. Sem preço,
// não há as colunas do custo; com ele, elas vêm no fim, para as outras não mudarem
// de lugar.
func usageCSV(view cp.UsageView) []byte {
	rows := view.Teams
	if view.Scope != cp.UsageOrganization {
		rows = []cp.UsageTeamTotals{{Name: view.TeamName, Kind: cp.UsageRowTeam, UsageTotals: view.Totals}}
	}
	var out bytes.Buffer
	columns := usageColumns
	if view.Currency != "" {
		columns = append(slices.Clone(columns), "custo", "moeda")
	}
	writeCSV(&out, columns)
	for _, row := range rows {
		name, people := row.Name, ""
		switch {
		case view.Scope == cp.UsageMine:
			name = "Meu uso"
		case row.Kind == cp.UsageRowPersonal:
			name = "Pessoal"
		case row.Kind == cp.UsageRowDeleted:
			name = "Times apagados"
		}
		if row.ActivePeople != nil {
			people = strconv.Itoa(*row.ActivePeople)
		}
		n := strconv.Itoa
		cells := []string{
			plainCell(name), view.From, view.To, view.TimeZone, people, n(row.Sessions.Total), n(row.Sessions.Assisted), n(row.Sessions.Autonomous),
			n(row.Tasks.Total), n(row.Tasks.Done), n(row.Tasks.Failed), n(row.Tasks.Stopped), n(row.Tasks.Active),
			hours(row.RunSeconds), hours(row.ByKind.Person), hours(row.ByKind.Task), hours(row.ByKind.Reserve), hours(row.CPUSeconds), gbHours(row.MemoryMBSeconds),
		}
		if row.Cost != nil {
			cells = append(cells, costCell(*row.Cost), plainCell(view.Currency))
		}
		writeCSV(&out, cells)
	}
	return out.Bytes()
}

// costCell corta os centavos incompletos, como a tela.
func costCell(cost int64) string { return fmt.Sprintf("%d.%02d", cost/1e6, cost%1e6/1e4) }

// writeCSV escreve uma linha com aspas em todos os campos. O encoding/csv só as põe
// quando há vírgula ou aspas: uma planilha que separa por ponto e vírgula, como a em
// português, dividiria o texto "x;=1+1" e tomaria o resto por fórmula.
func writeCSV(out *bytes.Buffer, fields []string) {
	for i, field := range fields {
		if i > 0 {
			out.WriteByte(',')
		}
		out.WriteString(`"` + strings.ReplaceAll(field, `"`, `""`) + `"`)
	}
	out.WriteByte('\n')
}

func hours(seconds int64) string { return strconv.FormatFloat(float64(seconds)/3600, 'f', 2, 64) }

func gbHours(mbSeconds int64) string {
	return strconv.FormatFloat(float64(mbSeconds)/1024/3600, 'f', 2, 64)
}

// plainCell impede que a planilha execute como fórmula um texto escrito por alguém.
func plainCell(text string) string {
	if text != "" && strings.ContainsRune("=+-@\t\r\n", rune(text[0])) {
		return "'" + text
	}
	return text
}
