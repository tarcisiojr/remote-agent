package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/jsonschema-go/jsonschema"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/webcookie"
	"remote-agents/internal/controlplane/webhooks"
)

// Este arquivo escreve a especificação OpenAPI 3.1 a partir da tabela de rotas
// e dos tipos Go. Nada é anotado à parte: a rota mudou, a especificação mudou.

type object = map[string]any

const (
	jsonMedia     = "application/json"
	componentsRef = "#/components/schemas/"
	sessionScheme = "session"
	tokenScheme   = "apiToken"
)

// handleOpenAPI responde a especificação desta instalação.
func (s *Server) handleOpenAPI(w http.ResponseWriter, _ *http.Request) {
	doc, err := s.spec()
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", jsonMedia)
	_, _ = w.Write(doc)
}

// openAPI monta a especificação das rotas.
func openAPI(table []route) ([]byte, error) {
	schemas := newSchemas(componentsRef)
	paths := map[string]object{}
	for _, rt := range table {
		op, err := operation(rt, schemas)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rt.pattern, err)
		}
		if paths[rt.path()] == nil {
			paths[rt.path()] = object{}
		}
		paths[rt.path()][strings.ToLower(rt.method())] = op
	}
	events, err := eventDocs(schemas)
	if err != nil {
		return nil, err
	}
	failure, err := schemas.of(errorBody{}, false)
	if err != nil {
		return nil, err
	}
	doc := object{
		"openapi": "3.1.0",
		"info": object{
			"title": "Remote Agents", "version": "1",
			"description": "API do control plane. As convenções estão em docs/development/api-rest.md, e o uso com tokens, em docs/development/api-tokens.md.",
		},
		"servers": []object{{"url": "/", "description": "Esta instalação"}},
		"paths":   paths,
		// O que a plataforma envia aos webhooks de saída.
		"webhooks": events,
		"components": object{
			"schemas":   schemas.defs,
			"responses": object{"Error": object{"description": "Recusa ou falha", "content": content(jsonMedia, failure)}},
			"parameters": object{
				"Limit":  queryParam(paramLimit, "Itens por página", object{"type": "integer", "minimum": 1, "maximum": maxLimit, "default": defaultLimit}),
				"Cursor": queryParam(paramCursor, "Continua de onde a página anterior parou: o `meta.page.nextCursor` dela", object{"type": "string"}),
				"Fields": queryParam(paramFields, "Só estes campos de cada item, separados por vírgula; o identificador sempre vem", object{"type": "string"}),
			},
			"securitySchemes": object{
				sessionScheme: object{
					"type": "apiKey", "in": "cookie", "name": webcookie.Name(webcookie.Session, true),
					"description": "Login no navegador. Sem HTTPS, o nome do cookie vem sem o prefixo `__Host-`. O que altera algo exige também o cabeçalho " + csrfHeader + ".",
				},
				tokenScheme: object{
					"type": "http", "scheme": "bearer",
					"description": "Token de API pessoal, criado em Configurações. Age como a pessoa, dentro das permissões (escopos) escolhidas.",
				},
			},
		},
	}
	return json.MarshalIndent(doc, "", "  ")
}

func content(media string, schema any) object { return object{media: object{"schema": schema}} }

func queryParam(name, about string, schema any) object {
	return object{"name": name, "in": "query", "description": about, "schema": schema}
}

func paramRef(name string) object { return object{"$ref": "#/components/parameters/" + name} }

var pathParam = regexp.MustCompile(`\{(\w+)\}`)

func operation(rt route, schemas *schemas) (object, error) {
	op := object{
		"operationId": operationID(rt), "summary": rt.summary, "tags": []string{strings.Split(rt.path(), "/")[3]},
		"security": security(rt),
	}
	if about := description(rt); about != "" {
		op["description"] = about
	}
	params := []object{}
	for _, m := range pathParam.FindAllStringSubmatch(rt.path(), -1) {
		params = append(params, object{"name": m[1], "in": "path", "required": true, "schema": object{"type": "string"}})
	}
	for _, p := range rt.query {
		q := queryParam(p.name, p.about, object{"type": "string"})
		q["required"] = p.required
		params = append(params, q)
	}
	if rt.list != nil {
		params = append(params, rt.list.params()...)
	}
	if rt.filters != nil {
		params = append(params, rt.filters.filterParams()...)
	}
	if len(params) > 0 {
		op["parameters"] = params
	}
	if rt.body != nil || rt.bodyMedia != "" {
		body, err := schemas.body(rt)
		if err != nil {
			return nil, err
		}
		op["requestBody"] = body
	}
	answer, err := schemas.answer(rt)
	if err != nil {
		return nil, err
	}
	failure := object{"$ref": "#/components/responses/Error"}
	op["responses"] = object{strconv.Itoa(rt.success()): answer, "4XX": failure, "5XX": failure}
	return op, nil
}

// operationID dá nome à operação para quem gera código: getSandboxesByIdChanges.
func operationID(rt route) string {
	out := strings.ToLower(rt.method())
	for part := range strings.SplitSeq(strings.TrimPrefix(rt.path(), "/api/v1/"), "/") {
		if name := pathParam.FindStringSubmatch(part); name != nil {
			part = "By-" + name[1]
		}
		for word := range strings.FieldsFuncSeq(part, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			out += exported(word)
		}
	}
	return out
}

func exported(name string) string { return strings.ToUpper(name[:1]) + name[1:] }

func security(rt route) []map[string][]cp.Scope {
	out := []map[string][]cp.Scope{{sessionScheme: {}}}
	if rt.anyToken || len(rt.scopes) > 0 {
		out = append(out, map[string][]cp.Scope{tokenScheme: append([]cp.Scope{}, rt.scopes...)})
	}
	return out
}

func description(rt route) string {
	access := "Só pelo navegador: não aceita token de API."
	switch {
	case rt.anyToken:
		access = "Aceita qualquer token de API."
	case len(rt.scopes) > 0:
		names := make([]string, len(rt.scopes))
		for i, s := range rt.scopes {
			names[i] = "`" + string(s) + "`"
		}
		access = "Token de API com " + strings.Join(names, " e ") + "."
	}
	return strings.TrimSpace(rt.note + "\n\n" + access)
}

// params são os parâmetros da lista, como parseList os aceita.
func (s listSpec) params() []object {
	out := []object{paramRef("Limit"), paramRef("Cursor"), paramRef("Fields")}
	out = append(out, queryParam(paramSort, "Ordem, como campo:asc ou campo:desc. Campos: "+strings.Join(s.sort, ", "), object{"type": "string"}))
	return append(out, s.filterParams()...)
}

// filterParams são só os filtros da lista.
func (s listSpec) filterParams() []object {
	out := []object{}
	types := map[fieldKind]object{
		textField: {"type": "string"}, numberField: {"type": "number"}, boolField: {"type": "boolean"}, timeField: {"type": "string", "format": "date-time"},
	}
	about := map[cp.FilterOp]string{
		cp.OpEq: "Igual a", cp.OpIn: "Um destes, separados por vírgula", cp.OpLike: "Contém o texto",
		cp.OpGt: "Maior que", cp.OpGte: "Maior ou igual a", cp.OpLt: "Menor que", cp.OpLte: "Menor ou igual a",
	}
	for _, field := range slices.Sorted(maps.Keys(s.filters)) {
		kind := s.filters[field]
		for _, op := range slices.Sorted(maps.Keys(operators(kind))) {
			name := field + "__" + string(op)
			if op == cp.OpEq {
				name = field
			}
			p := queryParam(name, about[op], types[kind])
			if op == cp.OpIn {
				p["schema"], p["explode"] = object{"type": "array", "items": types[kind], "maxItems": maxInValues}, false
			}
			out = append(out, p)
		}
	}
	return out
}

// schemas junta os esquemas dos tipos Go. Cada struct com nome vira um
// componente, e os outros se referem a ele.
type schemas struct {
	defs map[string]*jsonschema.Schema
	ref  string // onde os componentes ficam no documento
}

func newSchemas(ref string) *schemas {
	return &schemas{defs: map[string]*jsonschema.Schema{}, ref: ref}
}

// known são os tipos que não viram objeto.
var known = map[reflect.Type]*jsonschema.Schema{
	reflect.TypeFor[time.Time]():          {Type: "string", Format: "date-time"},
	reflect.TypeFor[cp.Scope]():           enum(cp.Scopes...),
	reflect.TypeFor[cp.Role]():            enum(cp.RoleAdmin, cp.RoleAuditor, cp.RoleDev),
	reflect.TypeFor[cp.TeamRole]():        enum(cp.TeamMaintainer, cp.TeamMember),
	reflect.TypeFor[cp.EventType]():       enum(append(cp.EventsFor(cp.WebhookOrganization), cp.EventPing)...),
	reflect.TypeFor[cp.WebhookScope]():    enum(cp.WebhookPersonal, cp.WebhookTeam, cp.WebhookOrganization),
	reflect.TypeFor[cp.WebhookState]():    enum(cp.WebhookActive, cp.WebhookPaused, cp.WebhookFailed, cp.WebhookGone),
	reflect.TypeFor[webhooks.Block]():     enum(webhooks.BlockPolicy, webhooks.BlockHost, webhooks.BlockAccess, webhooks.BlockTeam),
	reflect.TypeFor[cp.DeliveryStatus]():  enum(cp.DeliveryPending, cp.DeliveryDelivered, cp.DeliveryFailed, cp.DeliveryDiscarded),
	reflect.TypeFor[cp.DeliveryError]():   enum(cp.ErrorAddress, cp.ErrorNoAnswer, cp.ErrorTLS, cp.ErrorRejected, cp.ErrorPlatform),
	reflect.TypeFor[cp.AgentLoginState](): enum(cp.AgentLoginApart, cp.AgentLoginUnchecked, cp.AgentLoginNone, cp.AgentLoginUnknown, cp.AgentLoginKnown, cp.AgentLoginAsked),
	reflect.TypeFor[cp.Loss]():            enum(cp.LossContainer, cp.LossHome, cp.LossWorkspace),
	reflect.TypeFor[cp.SandboxState]():    enum(cp.StateProvisioning, cp.StateRunning, cp.StateSuspending, cp.StateSuspended, cp.StateResuming, cp.StateDeleting, cp.StateFailed),
}

func enum[T ~string](values ...T) *jsonschema.Schema {
	out := &jsonschema.Schema{Type: "string"}
	for _, v := range values {
		out.Enum = append(out.Enum, string(v))
	}
	return out
}

// of é o esquema do valor. input é o que se envia: quais campos faltam não vem
// do tipo, e a rota os diz.
func (s *schemas) of(v any, input bool) (*jsonschema.Schema, error) {
	return s.ofType(reflect.TypeOf(v), input)
}

func (s *schemas) ofType(t reflect.Type, input bool) (*jsonschema.Schema, error) {
	refs := maps.Clone(known)
	for _, st := range structsIn(t) {
		if err := s.define(st, input); err != nil {
			return nil, err
		}
		refs[st] = &jsonschema.Schema{Ref: s.ref + componentName(st, input)}
	}
	out, err := jsonschema.ForType(t, &jsonschema.ForOptions{TypeSchemas: refs})
	return tidy(out), err
}

func (s *schemas) define(t reflect.Type, input bool) error {
	name := componentName(t, input)
	if s.defs[name] != nil {
		return nil
	}
	refs := maps.Clone(known)
	s.defs[name] = &jsonschema.Schema{} // marca antes de descer, para um tipo que se contém
	for i := range t.NumField() {
		f := t.Field(i)
		if f.Tag.Get("json") == "-" {
			continue
		}
		for _, st := range structsIn(f.Type) {
			if f.Anonymous {
				// Os campos dela sobem para esta: só o que ela contém tem nome.
				for _, inner := range fieldStructs(st) {
					if err := s.define(inner, input); err != nil {
						return err
					}
					refs[inner] = &jsonschema.Schema{Ref: s.ref + componentName(inner, input)}
				}
				continue
			}
			if err := s.define(st, input); err != nil {
				return err
			}
			refs[st] = &jsonschema.Schema{Ref: s.ref + componentName(st, input)}
		}
	}
	out, err := jsonschema.ForType(t, &jsonschema.ForOptions{TypeSchemas: refs})
	if err != nil {
		return err
	}
	if input {
		out.Required = nil
	} else {
		out.AdditionalProperties = nil // a resposta pode ganhar campos
	}
	*s.defs[name] = *tidy(out)
	return nil
}

// fieldStructs são as structs com nome dos campos de t, inclusive as dos que
// ele embute.
func fieldStructs(t reflect.Type) []reflect.Type {
	out := []reflect.Type{}
	for i := range t.NumField() {
		f := t.Field(i)
		if f.Tag.Get("json") == "-" {
			continue
		}
		for _, st := range structsIn(f.Type) {
			if f.Anonymous {
				out = append(out, fieldStructs(st)...)
			} else {
				out = append(out, st)
			}
		}
	}
	return out
}

// structsIn é a struct com nome a que o tipo leva, por ponteiros, listas e mapas.
func structsIn(t reflect.Type) []reflect.Type {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t.Name() == "" || known[t] != nil {
		return nil
	}
	return []reflect.Type{t}
}

// componentName é o nome do tipo, com o do pacote quando ele não é o do domínio
// nem o da API. O que se envia tem nome próprio: nele nada é obrigatório.
func componentName(t reflect.Type, input bool) string {
	pkg := t.PkgPath()[strings.LastIndex(t.PkgPath(), "/")+1:]
	name := exported(t.Name())
	if pkg != "controlplane" && pkg != "api" && pkg != "protocol" && !strings.HasPrefix(strings.ToLower(name), pkg) {
		name = exported(pkg) + name
	}
	if input {
		name += "Input"
	}
	return name
}

// tidy acerta o que jsonschema-go diz e a API não faz: as listas saem sempre
// como lista, e uma referência opcional é ela ou nulo.
func tidy(s *jsonschema.Schema) *jsonschema.Schema {
	if s == nil {
		return nil
	}
	if s.Ref != "" && slices.Equal(s.Types, []string{"null"}) {
		return &jsonschema.Schema{AnyOf: []*jsonschema.Schema{{Ref: s.Ref}, {Type: "null"}}, Description: s.Description}
	}
	if slices.Equal(s.Types, []string{"null", "array"}) {
		s.Type, s.Types = "array", nil
	}
	s.Items = tidy(s.Items)
	if s.AdditionalProperties != nil && s.AdditionalProperties.Not == nil {
		s.AdditionalProperties = tidy(s.AdditionalProperties)
	}
	for name, p := range s.Properties {
		s.Properties[name] = tidy(p)
	}
	return s
}

func (s *schemas) body(rt route) (object, error) {
	if rt.bodyMedia != "" {
		return object{"required": true, "content": content(rt.bodyMedia, object{"type": "string", "format": "binary"})}, nil
	}
	schema, err := s.of(rt.body, true)
	if err != nil {
		return nil, err
	}
	if len(rt.needs) > 0 {
		schema = &jsonschema.Schema{AllOf: []*jsonschema.Schema{schema, {Required: rt.needs}}}
	}
	return object{"required": true, "content": content(jsonMedia, schema)}, nil
}

// output é o esquema da resposta da rota; nil se ela não tem corpo JSON.
func (s *schemas) output(rt route) (*jsonschema.Schema, error) {
	if rt.out == nil {
		return nil, nil
	}
	out, err := s.of(rt.out, false)
	if err != nil {
		return nil, err
	}
	if rt.orOut != nil {
		other, err := s.of(rt.orOut, false)
		if err != nil {
			return nil, err
		}
		out = &jsonschema.Schema{AnyOf: []*jsonschema.Schema{out, other}}
	}
	if rt.list == nil {
		return out, nil
	}
	meta, err := s.of(listMeta{}, false)
	return &jsonschema.Schema{
		Type: "object", Required: []string{"results", "meta"},
		Properties: map[string]*jsonschema.Schema{"results": {Type: "array", Items: out}, "meta": meta},
	}, err
}

// partial é o item de uma lista pedida com _fields.
func partial(l *listSpec) *jsonschema.Schema {
	return &jsonschema.Schema{Type: "object", Required: []string{l.id()}, Description: "Com `_fields`: só os campos pedidos e o identificador"}
}

func (s *schemas) answer(rt route) (object, error) {
	out := object{"description": http.StatusText(rt.success())}
	if rt.media != "" {
		types := object{}
		for _, media := range strings.Split(rt.media, ", ") {
			types[media] = object{"schema": object{"type": "string"}}
		}
		out["content"] = types
		return out, nil
	}
	schema, err := s.output(rt)
	if schema != nil && rt.list != nil {
		item := schema.Properties["results"]
		item.Items = &jsonschema.Schema{AnyOf: []*jsonschema.Schema{item.Items, partial(rt.list)}}
	}
	if schema != nil {
		out["content"] = content(jsonMedia, schema)
	}
	return out, err
}
