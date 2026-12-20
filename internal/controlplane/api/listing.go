package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	cp "remote-agents/internal/controlplane"
)

// Parâmetros de controle das listas. O "_" os separa dos filtros por campo.
const (
	paramLimit  = "_limit"
	paramCursor = "_cursor"
	paramSort   = "_sort"
	paramFields = "_fields"
	paramExpand = "_expand"

	defaultLimit = 50
	maxLimit     = 200
	maxInValues  = 50
)

type fieldKind int

const (
	textField fieldKind = iota
	numberField
	boolField
	timeField
)

// listSpec é o que uma lista aceita. Filtros e ordenação são sempre escolhidos
// aqui: o que não está na lista é recusado, nunca ignorado.
type listSpec struct {
	filters map[string]fieldKind
	sort    []string // campos de filters que ordenam
	key     string   // campo que identifica o item; vazio é "id"
}

func (s listSpec) id() string {
	if s.key == "" {
		return "id"
	}
	return s.key
}

type sortBy struct {
	Field string `json:"field"`
	Order string `json:"order"` // asc ou desc
}

type appliedFilter struct {
	Field    string      `json:"field"`
	Operator cp.FilterOp `json:"operator"`
	Values   []any       `json:"values"`
}

type pageInfo struct {
	Limit int `json:"limit"`
	Count int `json:"count"` // itens nesta página
	// NextCursor é nulo na última página.
	NextCursor *string `json:"nextCursor"`
}

type pageLinks struct {
	Self string  `json:"self"`
	Next *string `json:"next"`
}

type listMeta struct {
	Page    pageInfo        `json:"page"`
	Links   pageLinks       `json:"links"`
	Sort    []sortBy        `json:"sort"`
	Filters []appliedFilter `json:"filters"`
}

type listBody struct {
	Results any      `json:"results"`
	Meta    listMeta `json:"meta"`
}

// cursor é a posição na lista. Para o cliente é um texto opaco.
type cursor struct {
	Query  string    `json:"q"` // confere se ordenação e filtros são os mesmos
	ID     string    `json:"i"`
	Offset int       `json:"n,omitempty"`
	At     time.Time `json:"t,omitzero"`
}

type listRequest struct {
	spec    listSpec
	url     *url.URL
	limit   int
	sort    []sortBy
	filters []cp.Filter
	fields  []string
	after   *cursor
	query   string
}

func queryError(field, message string) *apiError {
	return &apiError{http.StatusBadRequest, "invalid_parameter", message, []errorItem{{Field: field, Location: "query", Message: message}}}
}

// parseList confere os parâmetros da lista; recusa o que não conhece.
func parseList(r *http.Request, spec listSpec) (listRequest, error) {
	req := listRequest{spec: spec, url: r.URL, limit: defaultLimit, filters: []cp.Filter{}, sort: []sortBy{}}
	values := r.URL.Query()
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if len(values[name]) > 1 {
			return req, queryError(name, "informe "+name+" uma vez só")
		}
		if err := req.set(name, values.Get(name)); err != nil {
			return req, err
		}
	}
	for _, name := range []string{paramCursor, paramLimit, paramFields} {
		values.Del(name)
	}
	sum := sha256.Sum256([]byte(values.Encode()))
	req.query = hex.EncodeToString(sum[:4])
	if req.after != nil && req.after.Query != req.query {
		return req, queryError(paramCursor, "este cursor é de outra consulta; recomece sem ele")
	}
	return req, nil
}

func (req *listRequest) set(name, value string) error {
	switch name {
	case paramLimit:
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > maxLimit {
			return queryError(name, "use um número de 1 a "+strconv.Itoa(maxLimit))
		}
		req.limit = n
	case paramCursor:
		raw, err := base64.RawURLEncoding.DecodeString(value)
		req.after = &cursor{}
		if err != nil || json.Unmarshal(raw, req.after) != nil || req.after.Offset < 0 {
			return queryError(name, "cursor inválido; use o que veio em meta.page.nextCursor")
		}
	case paramSort:
		return req.setSort(value)
	case paramFields:
		for f := range strings.SplitSeq(value, ",") {
			if f == "" {
				return queryError(name, "separe os campos por vírgula, sem espaços")
			}
			req.fields = append(req.fields, f)
		}
	default:
		return req.setFilter(name, value)
	}
	return nil
}

func (req *listRequest) setSort(value string) error {
	for part := range strings.SplitSeq(value, ",") {
		field, order, _ := strings.Cut(part, ":")
		if order == "" {
			order = "asc"
		}
		if !slices.Contains(req.spec.sort, field) || (order != "asc" && order != "desc") {
			return queryError(paramSort, "use campo:asc ou campo:desc; esta lista ordena por: "+strings.Join(req.spec.sort, ", "))
		}
		req.sort = append(req.sort, sortBy{field, order})
	}
	return nil
}

func (req *listRequest) setFilter(name, value string) error {
	field, suffix, hasOp := strings.Cut(name, "__")
	kind, known := req.spec.filters[field]
	op := cp.FilterOp(suffix)
	if !hasOp {
		op = cp.OpEq
	}
	if !known || strings.HasPrefix(name, "_") {
		return queryError(name, "parâmetro desconhecido; esta lista filtra por: "+strings.Join(slices.Sorted(maps.Keys(req.spec.filters)), ", "))
	}
	if !operators(kind)[op] || (hasOp && op == cp.OpEq) {
		return queryError(name, "operador não aceito neste campo")
	}
	parts := []string{value}
	if op == cp.OpIn {
		parts = strings.Split(value, ",")
	}
	if len(parts) > maxInValues {
		return queryError(name, "até "+strconv.Itoa(maxInValues)+" valores por filtro")
	}
	f := cp.Filter{Field: field, Op: op}
	for _, p := range parts {
		v, ok := parseValue(kind, p)
		if !ok {
			return queryError(name, "valor inválido para este campo")
		}
		f.Values = append(f.Values, v)
	}
	req.filters = append(req.filters, f)
	return nil
}

func operators(kind fieldKind) map[cp.FilterOp]bool {
	switch kind {
	case textField:
		return map[cp.FilterOp]bool{cp.OpEq: true, cp.OpIn: true, cp.OpLike: true}
	case boolField:
		return map[cp.FilterOp]bool{cp.OpEq: true}
	}
	return map[cp.FilterOp]bool{cp.OpEq: true, cp.OpIn: true, cp.OpGt: true, cp.OpGte: true, cp.OpLt: true, cp.OpLte: true}
}

func parseValue(kind fieldKind, text string) (any, bool) {
	var v any
	var err error
	switch kind {
	case numberField:
		v, err = strconv.ParseFloat(text, 64)
	case boolField:
		return text == "true", text == "true" || text == "false"
	case timeField:
		v, err = time.Parse(time.RFC3339, text)
	default:
		// O Postgres não guarda o caractere nulo.
		return text, !strings.Contains(text, "\x00")
	}
	return v, err == nil
}

// meta monta o envelope; next nulo é a última página.
func (req listRequest) meta(count int, next *cursor) listMeta {
	m := listMeta{Page: pageInfo{Limit: req.limit, Count: count}, Sort: req.sort, Filters: []appliedFilter{}}
	m.Links.Self = req.url.RequestURI()
	for _, f := range req.filters {
		m.Filters = append(m.Filters, appliedFilter{f.Field, f.Op, f.Values})
	}
	if next == nil {
		return m
	}
	next.Query = req.query
	raw, _ := json.Marshal(next) // só texto, número e data: não falha
	token := base64.RawURLEncoding.EncodeToString(raw)
	values := req.url.Query()
	values.Set(paramCursor, token)
	link := req.url.Path + "?" + values.Encode()
	m.Page.NextCursor, m.Links.Next = &token, &link
	return m
}

type record map[string]any

func toRecord(v any) (record, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	out := record{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // mantém os números como foram escritos
	return out, dec.Decode(&out)
}

// value lê o campo no tipo usado pelos filtros; nil se o item não o tem.
func (r record) value(field string, kind fieldKind) any {
	var text string
	switch v := r[field].(type) {
	case string:
		text = v
	case json.Number:
		text = v.String()
	case bool:
		return v
	default:
		return nil
	}
	v, ok := parseValue(kind, text)
	if !ok {
		return nil
	}
	return v
}

// pick devolve só os campos pedidos e o identificador. Campos vazios podem não
// vir no item, então um nome só é desconhecido se nenhum item o tiver.
func (req listRequest) pick(records []record) ([]record, error) {
	out := make([]record, 0, len(records))
	for _, r := range records {
		slim := record{req.spec.id(): r[req.spec.id()]}
		for _, f := range req.fields {
			if v, ok := r[f]; ok {
				slim[f] = v
			}
		}
		out = append(out, slim)
	}
	for _, f := range req.fields {
		_, filterable := req.spec.filters[f]
		if !filterable && len(records) > 0 && !slices.ContainsFunc(records, func(r record) bool { _, ok := r[f]; return ok }) {
			return nil, queryError(paramFields, "o campo "+f+" não existe")
		}
	}
	return out, nil
}

// writeList responde uma lista pequena, que já está inteira na memória.
func writeList[T any](w http.ResponseWriter, r *http.Request, spec listSpec, items []T) {
	req, err := parseList(r, spec)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	records := make([]record, 0, len(items))
	for _, item := range items {
		rec, err := toRecord(item)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		if req.matches(rec) {
			records = append(records, rec)
		}
	}
	slices.SortStableFunc(records, req.compare)
	start := req.start(records)
	end := min(start+req.limit, len(records))
	page := records[start:end]
	var next *cursor
	if end < len(records) {
		next = &cursor{ID: page[len(page)-1].text(spec.id()), Offset: end}
	}
	req.write(w, page, next)
}

func (r record) text(field string) string {
	s, _ := r.value(field, textField).(string)
	return s
}

func (req listRequest) write(w http.ResponseWriter, page []record, next *cursor) {
	if req.fields != nil {
		var err error
		if page, err = req.pick(page); err != nil {
			writeDomainError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, listBody{Results: page, Meta: req.meta(len(page), next)})
}

func (req listRequest) matches(rec record) bool {
	return !slices.ContainsFunc(req.filters, func(f cp.Filter) bool {
		v := rec.value(f.Field, req.spec.filters[f.Field])
		return v == nil || !f.Match(v)
	})
}

func (req listRequest) compare(a, b record) int {
	for _, s := range req.sort {
		kind := req.spec.filters[s.Field]
		order := cp.CompareValues(a.value(s.Field, kind), b.value(s.Field, kind))
		if s.Order == "desc" {
			order = -order
		}
		if order != 0 {
			return order
		}
	}
	return 0
}

// start acha onde continuar: depois do último item entregue ou, se ele foi
// apagado nesse meio tempo, na posição que ele ocupava.
func (req listRequest) start(records []record) int {
	if req.after == nil {
		return 0
	}
	i := slices.IndexFunc(records, func(r record) bool { return r.text(req.spec.id()) == req.after.ID })
	if i >= 0 {
		return i + 1
	}
	return min(max(req.after.Offset-1, 0), len(records))
}

// writePage responde uma lista paginada no banco, ordenada só pela data.
func writePage[T any](
	w http.ResponseWriter, r *http.Request, spec listSpec,
	fetch func(cp.PageQuery) ([]T, error), position func(T) cp.Position,
) {
	req, err := parseList(r, spec)
	if err == nil && len(req.sort) > 1 {
		err = queryError(paramSort, "esta lista aceita um critério só")
	}
	if err != nil {
		writeDomainError(w, err)
		return
	}
	q := cp.PageQuery{Filters: req.filters, Limit: req.limit + 1} // um a mais diz se há outra página
	if len(req.sort) == 0 {
		req.sort = []sortBy{{spec.sort[0], "desc"}}
	}
	q.Asc = req.sort[0].Order == "asc"
	if req.after != nil {
		q.After = &cp.Position{At: req.after.At, ID: req.after.ID}
	}
	items, err := fetch(q)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	var next *cursor
	if len(items) > req.limit {
		items = items[:req.limit]
		last := position(items[len(items)-1])
		next = &cursor{ID: last.ID, At: last.At}
	}
	page := make([]record, 0, len(items))
	for _, item := range items {
		rec, err := toRecord(item)
		if err != nil {
			writeDomainError(w, err)
			return
		}
		page = append(page, rec)
	}
	req.write(w, page, next)
}

// parseExpand lê o que trazer junto do recurso; só aceita o que ele oferece.
func parseExpand(r *http.Request, allowed ...string) (map[string]bool, error) {
	out := map[string]bool{}
	for name := range r.URL.Query() {
		if name != paramExpand {
			return nil, queryError(name, "parâmetro desconhecido")
		}
	}
	value := r.URL.Query().Get(paramExpand)
	if value == "" {
		return out, nil
	}
	for name := range strings.SplitSeq(value, ",") {
		if !slices.Contains(allowed, name) {
			return nil, queryError(paramExpand, "este recurso expande: "+strings.Join(allowed, ", "))
		}
		out[name] = true
	}
	return out, nil
}
