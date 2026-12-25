package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/auth"
	"remote-agents/internal/controlplane/cptest"
	"remote-agents/internal/controlplane/memstore"
	"remote-agents/internal/controlplane/tokens"
	"remote-agents/internal/protocol"
)

// tokenRoutes é o que um token de API alcança, com o escopo que cada rota pede.
var tokenRoutes = map[string][]cp.Scope{
	"GET /sandboxes":                             {cp.SandboxesRead},
	"GET /sandboxes/{id}":                        {cp.SandboxesRead},
	"GET /sandboxes/{id}/changes":                {cp.SandboxesRead},
	"POST /sandboxes":                            {cp.SandboxesWrite},
	"PATCH /sandboxes/{id}":                      {cp.SandboxesWrite},
	"POST /sandboxes/{id}/suspend":               {cp.SandboxesWrite},
	"POST /sandboxes/{id}/resume":                {cp.SandboxesWrite},
	"DELETE /sandboxes/{id}":                     {cp.SandboxesWrite},
	"POST /sandboxes/{id}/merge-requests":        {cp.SandboxesWrite},
	"POST /sandboxes/{id}/sessions":              {cp.SandboxesWrite},
	"DELETE /sandboxes/{id}/sessions/{name}":     {cp.SandboxesWrite},
	"POST /sandboxes/{id}/blueprints":            {cp.SandboxesWrite, cp.BlueprintsWrite},
	"GET /tasks":                                 {cp.TasksRead},
	"GET /triggers":                              {cp.TriggersRead},
	"POST /triggers":                             {cp.TriggersWrite},
	"PATCH /triggers/{id}":                       {cp.TriggersWrite},
	"DELETE /triggers/{id}":                      {cp.TriggersWrite},
	"GET /triggers/{id}/boards":                  {cp.TriggersRead},
	"GET /triggers/{id}/print-audience":          {cp.TriggersRead},
	"GET /triggers/{id}/reviews":                 {cp.TriggersRead},
	"POST /triggers/{id}/flow/check":             {cp.TriggersWrite},
	"PUT /triggers/{id}/flow":                    {cp.TriggersWrite},
	"DELETE /triggers/{id}/flow":                 {cp.TriggersWrite},
	"GET /queue":                                 {cp.TriggersWrite},
	"POST /triggers/{id}/queue/cancel":           {cp.TriggersWrite},
	"POST /triggers/{id}/queue/confirm":          {cp.TriggersWrite},
	"POST /tasks/{id}/cancel":                    {cp.TriggersWrite},
	"POST /tasks/{id}/confirm":                   {cp.TriggersWrite},
	"GET /schedules":                             {cp.SchedulesRead},
	"POST /schedules":                            {cp.SchedulesWrite},
	"PUT /schedules/{id}":                        {cp.SchedulesWrite},
	"POST /schedules/{id}/run":                   {cp.SchedulesWrite},
	"DELETE /schedules/{id}":                     {cp.SchedulesWrite},
	"GET /blueprints":                            {cp.BlueprintsRead},
	"GET /blueprints/{id}/network":               {cp.BlueprintsRead},
	"GET /blueprints/{id}":                       {cp.BlueprintsRead},
	"GET /blueprint-proposals":                   {cp.BlueprintsRead},
	"PUT /blueprints/{id}":                       {cp.BlueprintsWrite},
	"DELETE /blueprints/{id}":                    {cp.BlueprintsWrite},
	"POST /blueprints/{id}/duplicate":            {cp.BlueprintsWrite},
	"DELETE /blueprints/{id}/versions":           {cp.BlueprintsWrite},
	"GET /blueprints/{id}/versions/{n}/findings": {cp.BlueprintsRead},
	"POST /blueprints/{id}/versions/{n}/scan":    {cp.BlueprintsWrite},
	"GET /blueprints/{id}/upkeep":                {cp.BlueprintsRead},
	"GET /blueprints/{id}/runs":                  {cp.BlueprintsRead},
	"GET /blueprints/{id}/runs/{run}":            {cp.BlueprintsRead},
	"GET /image-exceptions":                      {cp.BlueprintsRead},
	"GET /memories":                              {cp.MemoriesRead},
	"GET /memories/{id}":                         {cp.MemoriesRead},
	"GET /memory-settings":                       {cp.MemoriesRead},
	"POST /memories":                             {cp.MemoriesWrite},
	"PUT /memories/{id}":                         {cp.MemoriesWrite},
	"DELETE /memories/{id}":                      {cp.MemoriesWrite},
	"PUT /memory-settings":                       {cp.MemoriesWrite},
	"GET /profiles/{level}":                      {cp.ProfileRead},
	"PUT /profiles/{level}/instructions":         {cp.ProfileWrite},
	"POST /profiles/{level}/skills":              {cp.ProfileWrite},
	"POST /profiles/{level}/imports":             {cp.ProfileWrite},
	"POST /profiles/{level}/playbooks":           {cp.ProfileWrite},
	"PUT /profile-items/{id}/playbook":           {cp.ProfileWrite},
	"POST /profile-items/{id}/render":            {cp.ProfileRead},
	"GET /profile-items/{id}/uses":               {cp.ProfileRead},
	"GET /playbooks":                             {cp.ProfileRead},
	"GET /playbook-examples":                     {cp.ProfileRead},
	"GET /profile-items/{id}":                    {cp.ProfileRead},
	"GET /profile-items/{id}/versions":           {cp.ProfileRead},
	"PUT /profile-items/{id}":                    {cp.ProfileWrite},
	"PUT /profile-items/{id}/state":              {cp.ProfileWrite},
	"POST /profile-items/{id}/restore":           {cp.ProfileWrite},
	"DELETE /profile-items/{id}":                 {cp.ProfileWrite},
	"GET /audit":                                 {cp.AuditRead},
	"GET /audit/export":                          {cp.AuditExport},
	"GET /usage":                                 {cp.UsageRead},
	"GET /usage/export":                          {cp.UsageRead},
	"GET /budgets":                               {cp.UsageRead},
	"GET /teams/{id}/budget":                     {cp.UsageRead},
	"GET /sandboxes/{id}/cost":                   {cp.UsageRead},
	"GET /openapi.json":                          nil, // qualquer token
}

// browserRoutes nunca aceitam um token, nem com todos os escopos.
var browserRoutes = []string{
	// Dizer que foi a pessoa que trocou a conta do agente: um agente não pode responder por ela.
	"GET /agent-logins", "POST /agent-logins/{agent}/confirm", "POST /agent-logins/{agent}/erase",
	// Ligar o teste, testar e emprestar a conta de código à manutenção.
	"PUT /blueprints/{id}/upkeep", "POST /blueprints/{id}/runs", "DELETE /blueprints/{id}/runs/{run}", "GET /blueprints/{id}/workspace",
	// O que dá acesso à tela, aos arquivos e às portas da sandbox.
	"GET /sandboxes/{id}/prints", "GET /sandboxes/{id}/prints/{print}", "DELETE /sandboxes/{id}/prints/{print}",
	"GET /sandboxes/{id}/prints/{print}/thumbnail", "GET /sandboxes/{id}/print-targets", "POST /sandboxes/{id}/prints/{print}/publish",
	"GET /sandboxes/{id}/sessions/{name}/terminal", "POST /sandboxes/{id}/uploads",
	"GET /sandboxes/{id}/sessions/{name}/shares", "POST /sandboxes/{id}/sessions/{name}/shares", "DELETE /sandboxes/{id}/sessions/{name}/shares",
	"DELETE /sandboxes/{id}/shares/{shareId}", "GET /shared-sessions", "GET /shared-sessions/{id}/terminal",
	"PUT /sandboxes/{id}/sessions/{name}/shares/access", "GET /shared-sessions/{id}/changes", "GET /shared-sessions/{id}/attachments", "GET /shared-sessions/{id}/attachments/{file}", "POST /shared-sessions/{id}/preview", "GET /shared-sessions/{id}/preview",
	"POST /sandboxes/{id}/shares/{shareId}/control", "DELETE /sandboxes/{id}/shares/{shareId}/control", "GET /shared-sessions/{id}/control", "DELETE /shared-sessions/{id}/control",
	"POST /shared-sessions/{id}/suggestions", "GET /shared-sessions/{id}/suggestions", "DELETE /shared-sessions/{id}/suggestions/{suggestionId}",
	// A gravação de uma sessão é só de quem a fez, na interface.
	"GET /sandboxes/{id}/sessions/{name}/recording", "POST /sandboxes/{id}/sessions/{name}/recording", "DELETE /sandboxes/{id}/sessions/{name}/recording",
	"GET /recordings", "GET /recordings/{id}/content", "GET /recordings/{id}/download", "DELETE /recordings/{id}", "GET /organization/recordings",
	"POST /sandboxes/{id}/suggestions/{suggestionId}/accept", "POST /sandboxes/{id}/suggestions/{suggestionId}/refuse",
	// Passar um trabalho adiante, recebê-lo e ler o resumo dele.
	"GET /sandboxes/{id}/handoff", "POST /sandboxes/{id}/handoff", "DELETE /sandboxes/{id}/handoff", "GET /sandboxes/{id}/brief", "GET /sandboxes/{id}/prompt",
	"GET /handoffs", "POST /handoffs/{id}/accept", "POST /handoffs/{id}/refuse",
	"GET /sandboxes/{id}/web-editor", "POST /sandboxes/{id}/web-editor", "DELETE /sandboxes/{id}/web-editor", "GET /web-editors/{id}/open",
	"GET /sandboxes/{id}/editor", "POST /sandboxes/{id}/editor", "DELETE /sandboxes/{id}/editor/{accessId}",
	"POST /editor/access", "DELETE /editor/access", "GET /editor/connect",
	// Pôr agentes para trabalhar em paralelo com a conta da pessoa.
	"GET /splits", "GET /splits/room", "POST /splits", "GET /splits/{id}", "POST /splits/{id}/confirm", "POST /splits/{id}/continue", "POST /splits/{id}/cancel", "POST /splits/{id}/separate",
	"DELETE /splits/{id}", "POST /splits/{id}/parts/{part}/retry", "POST /splits/{id}/parts/{part}/skip", "POST /splits/{id}/parts/{part}/finish",
	"POST /sandboxes/{id}/previews", "GET /sandboxes/{id}/previews/{port}",
	// Credenciais: segredos, contas de código, senha, tokens e o webhook.
	"GET /secrets", "PUT /secrets/{name}", "DELETE /secrets/{name}",
	"GET /variables", "PUT /variables", "DELETE /variables/{id}", "GET /sandboxes/{id}/variables",
	"PUT /sandboxes/{id}/variables/{name}", "DELETE /sandboxes/{id}/variables/{name}",
	"GET /teams/{id}/variables", "PUT /teams/{id}/variables", "DELETE /teams/{id}/variables/{variableId}",
	"GET /profiles/{level}/mcp-servers", "POST /profiles/{level}/mcp-servers", "PUT /mcp-servers/{id}", "DELETE /mcp-servers/{id}", "POST /mcp-servers/{id}/test", "PUT /mcp-servers/{id}/issuer",
	"POST /mcp-servers/{id}/login", "PATCH /mcp-servers/{id}/login", "DELETE /mcp-servers/{id}/login", "GET /mcp-logins", "GET /mcp-authorizations/{id}",
	"GET /connections", "POST /connections", "GET /connections/match", "GET /connections/servers",
	"POST /connection-authorizations", "GET /connection-authorizations/{id}", "POST /connection-authorizations/{id}/confirm", "DELETE /connection-authorizations/{id}",
	"GET /code-apps", "POST /code-apps", "PATCH /code-apps/{id}", "DELETE /code-apps/{id}",
	"PATCH /connections/{id}", "DELETE /connections/{id}", "GET /connections/{id}/permissions", "GET /connections/{id}/usage",
	// A segurança das imagens: aceitar uma falha e trocar a chave são decisões de gente.
	"POST /image-exceptions", "DELETE /image-exceptions/{id}", "GET /image-cleanup", "PUT /image-cleanup", "DELETE /image-cleanup/leftovers", "POST /image-cleanup/compact", "GET /image-security", "POST /image-security/signing-key/rotate",
	// As listas de repositórios: um token não muda o que o limita, nem procura com a conta.
	"GET /connections/{id}/repositories", "POST /connections/{id}/repositories/impact",
	"GET /organization/repositories", "PUT /organization/repositories", "POST /organization/repositories/impact",
	"GET /teams/{id}/connections", "POST /teams/{id}/connections",
	"PATCH /teams/{id}/connections/{connectionId}", "DELETE /teams/{id}/connections/{connectionId}",
	"GET /teams/{id}/connections/{connectionId}/permissions", "GET /teams/{id}/connections/{connectionId}/usage",
	"GET /teams/{id}/connections/{connectionId}/repositories", "POST /teams/{id}/connections/{connectionId}/repositories/impact",
	// Escolher uma instalação lê, com a conta da pessoa, o que ela administra.
	"GET /teams/{id}/installations", "GET /teams/{id}/installations/{installationId}/repositories",
	"POST /teams/{id}/installations", "PUT /teams/{id}/connections/{connectionId}/installation",
	"GET /teams/{id}/repositories", "PUT /teams/{id}/repositories", "POST /teams/{id}/repositories/impact",
	"GET /me", "PUT /me/password", "GET /me/logins", "DELETE /me/logins", "DELETE /me/logins/{id}", "GET /me/login", "POST /me/login/activity", "GET /me/second-factor", "POST /me/second-factor", "POST /me/second-factor/confirm", "POST /me/second-factor/recovery-codes", "POST /me/second-factor/disable", "GET /triggers/{id}/webhook", "GET /print-audience",
	"GET /tokens", "POST /tokens", "DELETE /tokens/{id}", "GET /token-policy", "PUT /token-policy", "GET /access/tokens",
	// Os webhooks de saída abrem um canal que sobrevive ao token.
	"GET /webhooks", "POST /webhooks", "PATCH /webhooks/{id}", "DELETE /webhooks/{id}", "POST /webhooks/{id}/secret", "POST /webhooks/{id}/ping",
	"GET /webhooks/{id}/deliveries", "POST /webhooks/{id}/deliveries/{deliveryId}/resend", "GET /webhook-policy", "PUT /webhook-policy",
	// Pessoas, provedores, times e organização.
	"GET /access", "PATCH /access", "GET /access/providers", "POST /access/providers", "PUT /access/providers/{id}", "DELETE /access/providers/{id}", "GET /access/scim/{provider}", "PUT /access/scim/{provider}", "POST /access/scim/{provider}/tokens", "DELETE /access/scim/{provider}/tokens/{id}", "GET /access/groups/{provider}", "PUT /access/groups/{provider}",
	"GET /access/people", "POST /access/people", "PUT /access/people/{id}", "POST /access/people/{id}/password", "DELETE /access/people/{id}/logins", "DELETE /access/people/{id}/second-factor",
	"GET /organization/policy-file", "POST /organization/policy-file/compare", "POST /organization/policy-file/apply",
	"GET /organization", "PUT /organization", "GET /teams", "POST /teams", "GET /teams/{id}", "PUT /teams/{id}", "DELETE /teams/{id}",
	"GET /teams/{id}/members", "POST /teams/{id}/members", "PUT /teams/{id}/members/{userId}", "DELETE /teams/{id}/members/{userId}",
	// O que mostra ou muda o perfil do time e da organização.
	"PUT /profile-items/{id}/dismissed", "GET /profile-preview", "GET /profile-policy", "PUT /profile-policy",
	"GET /teams/{id}/profile-policy", "PUT /teams/{id}/profile-policy", "GET /sandboxes/{id}/profile", "POST /sandboxes/{id}/profile",
	// O preço e a verba dos times: um token não muda o próprio limite.
	"PUT /budgets/price", "DELETE /budgets/price", "PUT /teams/{id}/budget", "DELETE /teams/{id}/budget",
	// Configuração da plataforma.
	"GET /agents", "PUT /agents", "DELETE /agents", "POST /agents/custom", "PUT /agents/custom/{id}", "DELETE /agents/custom/{id}",
	"GET /limits", "PUT /limits", "DELETE /limits", "POST /limits/preview", "GET /retention", "PUT /retention", "POST /retention/preview", "GET /policy", "GET /policy/docker", "GET /policy/web-editor",
	"GET /network/hosts", "POST /network/hosts", "DELETE /network/hosts/{host}", "GET /network/blocks",
	"GET /network/identity", "GET /network/requests", "POST /network/requests", "DELETE /network/requests/{id}", "POST /network/requests/{id}/approve", "POST /network/requests/{id}/reject",
	"GET /network/grants", "DELETE /network/grants/{blueprint}/{host}", "GET /teams/{id}/network", "DELETE /teams/{id}/network/{host}", "GET /sandboxes/{id}/network",

	"GET /themes", "POST /themes", "PUT /themes/active", "GET /themes/{id}/theme.css", "DELETE /themes/{id}",
	"GET /notifications", "PUT /notifications/google-chat", "DELETE /notifications/google-chat",
	// Uma conta de chat ligada fala com os agentes depois de o token ser revogado.
	"GET /chat/channels", "PUT /chat/channels/{service}", "DELETE /chat/channels/{service}", "POST /chat/channels/{service}/test",
	"GET /chat/accounts", "POST /chat/accounts/{service}/code", "DELETE /chat/accounts/{service}",
	// Um token vazado não abre a rede das sandboxes.
	"PUT /blueprints/{id}/network", "DELETE /blueprints/{id}/network",
	// Aprovar o que um agente propôs é decisão de gente.
	"POST /blueprint-proposals/{id}/approve", "DELETE /blueprint-proposals/{id}",
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// issue liga os tokens e dá um à pessoa.
func issue(t *testing.T, store cp.Store, user cp.User, scopes ...cp.Scope) string {
	t.Helper()
	ctx := context.Background()
	if err := store.SetAPITokenPolicy(ctx, cp.APITokenPolicy{Enabled: true, MaxDays: 90}); err != nil {
		t.Fatal(err)
	}
	list, _ := store.ListAPITokens(ctx, user.ID)
	s := tokens.New(store, nopAudit{}, slog.New(slog.DiscardHandler))
	_, secret, err := s.Create(ctx, user, tokens.CreateRequest{Name: fmt.Sprint("t", len(list)), Scopes: scopes})
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

type nopAudit struct{}

func (nopAudit) Audit(context.Context, cp.User, string, string, string) {}

func person(t *testing.T, store *memstore.Store, id auth.Identity) cp.User {
	t.Helper()
	u, err := store.UpsertUser(context.Background(), cp.User{Subject: id.Subject, Email: id.Email, Name: id.Name, Role: id.Role})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// Toda rota está numa das duas tabelas, e responde como elas dizem. Uma rota
// nova sem linha aqui falha, e nasce fechada para tokens.
func TestRotasEEscopos(t *testing.T) {
	srv, store := fullServer(t)
	api := srv.Handler()
	admin := person(t, store, ops)
	all := issue(t, store, admin, cp.Scopes...)
	call := func(rt route, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(rt.method(), strings.NewReplacer("{", "", "}", "").Replace(rt.path()), strings.NewReader("{}"))
		r.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, r)
		return rec
	}
	for _, rt := range srv.table {
		name := strings.Replace(rt.pattern, "/api/v1", "", 1)
		scopes, open := tokenRoutes[name]
		closed := slices.Contains(browserRoutes, name)
		if open == closed {
			t.Errorf("%s: precisa estar em tokenRoutes ou em browserRoutes, e só em uma", name)
			continue
		}
		if !slices.Equal(rt.scopes, scopes) || rt.anyToken != (open && scopes == nil) {
			t.Errorf("%s declara %v (qualquer token: %v), e a tabela diz %v", name, rt.scopes, rt.anyToken, scopes)
		}
		if closed {
			rec := call(rt, all)
			if rt.ownLogin && rec.Code == http.StatusSeeOther && rec.Header().Get("Location") == "/" {
				continue // vai para o login
			}
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"token_not_allowed"`) {
				t.Errorf("%s com um token de administrador: %d %s", name, rec.Code, rec.Body)
			}
			continue
		}
		for _, need := range scopes {
			others := slices.DeleteFunc(slices.Clone(cp.Scopes), func(s cp.Scope) bool { return s.Covers(need) })
			_ = store.DeleteAPIToken(context.Background(), lastToken(t, store, admin))
			rec := call(rt, issue(t, store, admin, others...))
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"insufficient_scope"`) || !strings.Contains(rec.Body.String(), string(need)) ||
				!strings.Contains(rec.Header().Get("WWW-Authenticate"), `scope="`+string(need)+`"`) {
				t.Errorf("%s sem %s: %d %s", name, need, rec.Code, rec.Body)
			}
		}
	}
	if n := len(tokenRoutes) + len(browserRoutes); n != len(srv.table) {
		t.Errorf("%d rotas nas tabelas do teste, %d no servidor", n, len(srv.table))
	}
}

// lastToken é o último token da pessoa, fora o primeiro.
func lastToken(t *testing.T, store *memstore.Store, user cp.User) string {
	t.Helper()
	list, err := store.ListAPITokens(context.Background(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 2 {
		return ""
	}
	return list[0].ID
}

// Do administrador que liga os tokens ao script que usa um, até a revogação.
func TestTokenDePontaAPonta(t *testing.T) {
	h := newFullHarness(t)
	admin, c := h.login(t, ops), h.login(t, ana)
	v1 := h.ts.URL + "/api/v1"
	create := `{"name":"CI","scopes":["sandboxes:write"],"expiresInDays":7}`
	if status, body := do(t, c, http.MethodPost, v1+"/tokens", create, csrf); status != http.StatusConflict || !strings.Contains(body, "desligou") {
		t.Fatalf("de fábrica, desligados: %d %s", status, body)
	}
	if status, body := do(t, c, http.MethodPut, v1+"/token-policy", `{"enabled":true,"maxDays":30,"loginDays":30}`, csrf); status != http.StatusForbidden {
		t.Fatalf("regras por quem não administra: %d %s", status, body)
	}
	if status, body := do(t, admin, http.MethodPut, v1+"/token-policy", `{"enabled":true,"maxDays":30}`, csrf); status != http.StatusUnprocessableEntity || !strings.Contains(body, "loginDays") {
		t.Fatalf("esquecer loginDays não pode desligar a exigência: %d %s", status, body)
	}
	if status, body := do(t, admin, http.MethodPut, v1+"/token-policy", `{"enabled":true,"maxDays":30,"loginDays":30}`, csrf); status != http.StatusNoContent {
		t.Fatalf("ligar: %d %s", status, body)
	}
	if status, body := do(t, c, http.MethodGet, v1+"/token-policy", "", nil); status != http.StatusOK || body != `{"enabled":true,"maxDays":30,"loginDays":30}`+"\n" {
		t.Fatalf("regras: %d %s", status, body)
	}
	if status, _ := do(t, c, http.MethodPost, v1+"/tokens", create, nil); status != http.StatusForbidden {
		t.Fatalf("criar sem o cabeçalho anti-CSRF: %d", status)
	}
	status, body := do(t, c, http.MethodPost, v1+"/tokens", create, csrf)
	var made struct{ ID, Secret, Hint string }
	_ = json.Unmarshal([]byte(body), &made)
	if status != http.StatusCreated || !strings.HasSuffix(made.Secret, made.Hint) || made.Hint == "" {
		t.Fatalf("criar: %d %s", status, body)
	}

	// Sem cookie e sem anti-CSRF: o token basta.
	status, body = do(t, http.DefaultClient, http.MethodPost, v1+"/sandboxes", `{"blueprint":"linux-claude"}`, bearer(made.Secret))
	var sb struct{ ID string }
	_ = json.Unmarshal([]byte(body), &sb)
	if status != http.StatusAccepted || sb.ID == "" {
		t.Fatalf("sandbox pelo token: %d %s", status, body)
	}
	h.svc.Wait()
	if status, body = do(t, http.DefaultClient, http.MethodGet, v1+"/sandboxes/"+sb.ID, "", bearer(made.Secret)); status != http.StatusOK ||
		strings.Contains(body, "sandbox:preview") || !strings.Contains(body, "sandbox:delete") {
		t.Errorf("o que o token pode na sandbox: %d %s", status, body)
	}
	_, spec := do(t, http.DefaultClient, http.MethodGet, v1+"/openapi.json", "", bearer(made.Secret))
	if !strings.Contains(spec, `"openapi": "3.1.0"`) {
		t.Errorf("especificação: %.80s", spec)
	}

	// A auditoria diz qual token foi, e o valor não aparece em lugar nenhum.
	_, audit := do(t, admin, http.MethodGet, v1+"/audit?tokenId="+made.ID, "", nil)
	if !strings.Contains(audit, `"action":"sandbox.create"`) || !strings.Contains(audit, `"tokenName":"CI"`) || strings.Contains(audit, "token.create") {
		t.Errorf("auditoria do token: %s", audit)
	}
	_, everything := do(t, admin, http.MethodGet, v1+"/audit", "", nil)
	_, mine := do(t, c, http.MethodGet, v1+"/tokens", "", nil)
	_, others := do(t, admin, http.MethodGet, v1+"/access/tokens?ownerEmail=ana@x.com", "", nil)
	if !strings.Contains(mine, `"lastUsedAt"`) || !strings.Contains(others, `"ownerEmail":"ana@x.com"`) || !strings.Contains(everything, "token.create") {
		t.Errorf("listas: %s %s", mine, others)
	}
	if strings.Contains(everything+mine+others+spec, made.Secret) {
		t.Error("o valor do token voltou numa resposta")
	}
	if status, body := do(t, c, http.MethodGet, v1+"/access/tokens", "", nil); status != http.StatusForbidden {
		t.Errorf("os de todos, para quem não administra: %d %s", status, body)
	}

	if status, body := do(t, admin, http.MethodDelete, v1+"/tokens/"+made.ID, "", csrf); status != http.StatusNoContent {
		t.Fatalf("revogar: %d %s", status, body)
	}
	if status, body := do(t, http.DefaultClient, http.MethodGet, v1+"/sandboxes", "", bearer(made.Secret)); status != http.StatusUnauthorized || !strings.Contains(body, "revogado") {
		t.Errorf("revogado: %d %s", status, body)
	}
	for _, bad := range []string{`{`, `{"nome":"x"}`} {
		for _, r := range [][2]string{{"POST", "/tokens"}, {"PUT", "/token-policy"}} {
			if status, _ := do(t, admin, r[0], v1+r[1], bad, csrf); status != http.StatusBadRequest {
				t.Errorf("%v com corpo torto: %d", r, status)
			}
		}
	}
}

// Com o cabeçalho do token, a sessão do navegador não conta: um token que não
// vale responde 401, e um sem escopo não se completa com ela.
func TestTokenNuncaCaiNaSessao(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	user := person(t, h.store, ana)
	reader := issue(t, h.store, user, cp.TasksRead)
	v1 := h.ts.URL + "/api/v1"
	for name, r := range map[string]struct {
		path, authorization string
		status              int
		code                string
	}{
		"sem token":            {"/me", "", 200, `"email"`},
		"outro esquema":        {"/me", "Basic cmF0Xw==", 200, `"email"`},
		"inventado":            {"/sandboxes", "Bearer rat_inventado", 401, "invalid_token"},
		"inventado, em /me":    {"/me", "Bearer rat_inventado", 401, "invalid_token"},
		"só o prefixo":         {"/sandboxes", "bearer  rat_", 401, "invalid_token"},
		"com tabulação":        {"/me", "Bearer\trat_inventado", 401, "invalid_token"},
		"com outro nome":       {"/me", "Token rat_inventado", 401, "invalid_token"},
		"sem o escopo":         {"/sandboxes", "Bearer " + reader, 403, "insufficient_scope"},
		"rota do navegador":    {"/me", "Bearer " + reader, 403, "token_not_allowed"},
		"recurso não existe":   {"/sandboxes/nao", "Bearer " + reader, 403, "insufficient_scope"},
		"esquema em maiúscula": {"/sandboxes", "BEARER " + reader, 403, "insufficient_scope"},
	} {
		status, body := do(t, c, http.MethodGet, v1+r.path, "", map[string]string{"Authorization": r.authorization})
		if status != r.status || !strings.Contains(body, r.code) {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	req, _ := http.NewRequest(http.MethodGet, v1+"/sandboxes", nil)
	req.Header.Add("Authorization", "Basic eA==")
	req.Header.Add("Authorization", "Bearer rat_inventado")
	resp, err := c.Do(req)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || !strings.Contains(resp.Header.Get("WWW-Authenticate"), "invalid_token") {
		t.Errorf("token no segundo cabeçalho: %v %v", resp, err)
	}
	resp.Body.Close()
	resp, _ = http.Get(v1 + "/sandboxes")
	if resp.StatusCode != http.StatusUnauthorized || !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer") {
		t.Errorf("sem nada: %d %v", resp.StatusCode, resp.Header)
	}
	resp.Body.Close()
}

// O terminal é da pessoa, no navegador: nem o token com todos os escopos, nem
// junto com o cookie e a origem certa.
func TestWebSocketRecusaToken(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	token := issue(t, h.store, person(t, h.store, ana), cp.Scopes...)
	headers := map[string]string{
		"Authorization": "Bearer " + token, "Upgrade": "websocket", "Connection": "Upgrade", "Origin": "http://localhost:5173",
	}
	status, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1/sandboxes/x/sessions/s/terminal", "", headers)
	if status != http.StatusForbidden || !strings.Contains(body, "token_not_allowed") {
		t.Errorf("terminal: %d %s", status, body)
	}
}

// A pessoa do token é a de agora: bloqueio, papel e validade valem no pedido
// seguinte.
func TestMudancasValemNoPedidoSeguinte(t *testing.T) {
	h := newHarness(t)
	admin := person(t, h.store, ops)
	other := auth.Identity{Subject: "ops2", Email: "ops2@x.com", Name: "Ops 2", Role: cp.RoleAdmin}
	person(t, h.store, other)
	token := issue(t, h.store, admin, cp.AuditRead, cp.SandboxesWrite)
	ctx := context.Background()
	get := func(path string, want int, text string) {
		t.Helper()
		if status, body := do(t, http.DefaultClient, http.MethodGet, h.ts.URL+"/api/v1"+path, "", bearer(token)); status != want || !strings.Contains(body, text) {
			t.Errorf("%s: %d %s, esperado %d", path, status, body, want)
		}
	}
	access := func(role cp.Role, disabled bool) {
		t.Helper()
		if err := h.store.SetUserAccess(ctx, admin.ID, role, disabled); err != nil {
			t.Fatal(err)
		}
	}
	get("/audit", 200, "results")
	access(cp.RoleDev, false)
	get("/audit", 403, "forbidden")
	get("/sandboxes", 200, "results")
	access(cp.RoleAuditor, false)
	if status, body := do(t, http.DefaultClient, http.MethodPost, h.ts.URL+"/api/v1/sandboxes", `{"blueprint":"linux-claude"}`, bearer(token)); status != http.StatusForbidden {
		t.Errorf("auditor cria sandbox: %d %s", status, body)
	}
	access(cp.RoleAdmin, true)
	get("/audit", 401, "bloqueado")
	access(cp.RoleAdmin, false)
	get("/audit", 200, "results")
	_ = h.store.SetAPITokenPolicy(ctx, cp.APITokenPolicy{MaxDays: 90})
	get("/audit", 401, "desligou")
	_ = h.store.SetAPITokenPolicy(ctx, cp.APITokenPolicy{Enabled: true, MaxDays: 0})
	get("/audit", 401, "venceu")
}

// O segredo do webhook é do navegador, mesmo para quem cria o gatilho.
func TestTokenNaoRecebeOSegredoDoWebhook(t *testing.T) {
	h := newFullHarness(t)
	token := issue(t, h.store, person(t, h.store, ana), cp.TriggersWrite)
	const trigger = `{"repoUrl":"https://gitlab.com/g/p","blueprint":"linux-claude"}`
	status, body := do(t, http.DefaultClient, http.MethodPost, h.ts.URL+"/api/v1/triggers", trigger, bearer(token))
	if status != http.StatusCreated || strings.Contains(body, `"secret"`) || strings.Contains(body, "trigger:secret") {
		t.Errorf("pelo token: %d %s", status, body)
	}
	if _, body := do(t, h.login(t, ana), http.MethodPost, h.ts.URL+"/api/v1/triggers", trigger, csrf); !strings.Contains(body, `"secret"`) {
		t.Errorf("pelo navegador: %s", body)
	}
}

// Trocar a conta de código é escolher outra identidade: só pelo navegador. Ao
// criar, o token escolhe entre as contas da própria pessoa, como na tela.
func TestTokenNaoTrocaAContaDeCodigo(t *testing.T) {
	s := newTeam(t, false)
	ids := s.fresh(t)
	ctx := context.Background()
	dona := s.users["dona"]
	for id, owner := range map[string]string{"con-outra": dona.ID, "con-alheia": s.users["membro"].ID} {
		if err := s.h.store.CreateConnection(ctx, cp.Connection{ID: id, OwnerID: owner, Provider: "gitlab", Name: id, BaseURL: "https://gitlab.com", Username: "u", Repositories: cp.AllRepos}, 0); err != nil {
			t.Fatal(err)
		}
	}
	token := issue(t, s.h.store, dona, cp.SandboxesWrite, cp.TriggersWrite, cp.SchedulesWrite)
	as := func(method, path, body string) (int, string) {
		return do(t, http.DefaultClient, method, s.h.ts.URL+"/api/v1"+path, body, bearer(token))
	}
	edit := func(extra string) string {
		return `{"name":"n","repoUrl":"https://gitlab.com/g/p","blueprint":"linux-claude","instructions":"i","cron":"0 9 * * *","timeZone":"UTC"` + extra + `}`
	}
	for _, r := range []struct{ method, path, body string }{
		{"PATCH", "/sandboxes/" + ids["/sandboxes/"], `{"connectionId":"con-outra"}`},
		{"PATCH", "/triggers/" + ids["/triggers/"], `{"connectionId":"con-outra"}`},
		{"PUT", "/schedules/" + ids["/schedules/"], edit(`,"connectionId":"con-outra"`)},
	} {
		if status, body := as(r.method, r.path, r.body); status != http.StatusForbidden || !strings.Contains(body, "token_not_allowed") {
			t.Errorf("%s %s: %d %s", r.method, r.path, status, body)
		}
	}
	if sb, _ := s.h.store.GetSandbox(ctx, ids["/sandboxes/"]); sb.ConnectionID == "con-outra" {
		t.Error("a sandbox trocou de conta")
	}
	for _, id := range []string{ids["/triggers/"], ids["/schedules/"]} {
		if tr, _ := s.h.store.GetTrigger(ctx, id); tr.ConnectionID == "con-outra" {
			t.Errorf("%s trocou de conta", id)
		}
	}

	creations := map[string]func(account string) string{
		"/sandboxes": func(a string) string {
			return `{"blueprint":"linux-claude","repoUrl":"https://gitlab.com/g/p","connectionId":"` + a + `"}`
		},
		"/triggers": func(a string) string {
			return `{"blueprint":"linux-claude","repoUrl":"https://gitlab.com/g/p","connectionId":"` + a + `"}`
		},
		"/schedules": func(a string) string { return edit(`,"connectionId":"` + a + `"`) },
	}
	for path, body := range creations {
		if status, got := as("POST", path, body("con-alheia")); status < 400 || status >= 500 {
			t.Errorf("POST %s com a conta de outra pessoa: %d %s", path, status, got)
		}
		if status, got := as("POST", path, body("con-outra")); status >= 300 {
			t.Errorf("POST %s com uma conta da pessoa: %d %s", path, status, got)
		}
	}
}

// O fim da tela pode ter um segredo impresso: ele vai só com sandboxes:write.
func TestTokenDeLeituraNaoVeATela(t *testing.T) {
	live := &cptest.Live{}
	h := newHarnessLive(t, Config{PublicURL: "/"}, live)
	user := person(t, h.store, ana)
	sb, err := h.svc.CreateSandbox(context.Background(), user, cp.CreateSandboxRequest{Blueprint: "linux-claude"})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.Wait()
	live.Connected = []cp.LiveSandbox{{ID: sb.ID, Ports: []int{3000}, Sessions: []protocol.SessionInfo{{
		Name: "s1", Title: "Corrigir o login", Preview: []string{"SENHA=abc"}, Alert: &protocol.SessionAlert{Kind: protocol.AlertQuestion, Text: "uso SENHA=abc?"},
	}}}}
	for scope, screen := range map[cp.Scope]bool{cp.SandboxesRead: false, cp.SandboxesWrite: true} {
		token := issue(t, h.store, user, scope)
		for _, path := range []string{"/sandboxes", "/sandboxes/" + sb.ID} {
			status, body := do(t, http.DefaultClient, http.MethodGet, h.ts.URL+"/api/v1"+path, "", bearer(token))
			if status != http.StatusOK || !strings.Contains(body, "Corrigir o login") || !strings.Contains(body, "3000") ||
				strings.Contains(body, "SENHA=abc") != screen || strings.Contains(body, `"alert"`) != screen {
				t.Errorf("%s em %s: %d %s", scope, path, status, body)
			}
		}
	}
}

// Um escopo não alcança o recurso do outro pela rota dele.
func TestAgendamentoEGatilhoNaoSeMisturam(t *testing.T) {
	s := newTeam(t, false)
	ids := s.fresh(t)
	schedules := issue(t, s.h.store, s.users["dona"], cp.SchedulesWrite)
	v1 := s.h.ts.URL + "/api/v1"
	if status, body := do(t, http.DefaultClient, http.MethodDelete, v1+"/schedules/"+ids["/triggers/"], "", bearer(schedules)); status != http.StatusForbidden {
		t.Errorf("apagar um gatilho com schedules:write: %d %s", status, body)
	}
	if status, body := do(t, http.DefaultClient, http.MethodDelete, v1+"/schedules/"+ids["/schedules/"], "", bearer(schedules)); status != http.StatusNoContent {
		t.Errorf("apagar o agendamento: %d %s", status, body)
	}
}

func TestTokensComOBancoForaDoAr(t *testing.T) {
	h := newFaultyHarness(t)
	admin := h.login(t, ops)
	token := issue(t, h.store, person(t, h.store, ops), cp.SandboxesRead)
	for _, c := range []struct{ fail, method, path, body string }{
		{"ListAPITokens", "GET", "/tokens", ""},
		{"ListAPITokens", "GET", "/access/tokens", ""},
		{"CreateAPIToken", "POST", "/tokens", `{"name":"x","scopes":["tasks:read"]}`},
		{"APITokenPolicy", "GET", "/token-policy", ""},
		{"SetAPITokenPolicy", "PUT", "/token-policy", `{"enabled":true,"maxDays":9,"loginDays":0}`},
	} {
		h.db.Fail(c.fail)
		if status, body := do(t, admin, c.method, h.ts.URL+"/api/v1"+c.path, c.body, csrf); status != http.StatusInternalServerError || strings.Contains(body, "simulada") {
			t.Errorf("%s: %d %s", c.fail, status, body)
		}
	}
	h.db.Fail("FindAPIToken")
	if status, body := do(t, admin, http.MethodGet, h.ts.URL+"/api/v1/sandboxes", "", bearer(token)); status != http.StatusInternalServerError {
		t.Errorf("sem conferir o token, ninguém entra: %d %s", status, body)
	}
}

// A pessoa lê a organização; só quem administra a muda, e pelo navegador.
func TestOrganizacaoPelaAPI(t *testing.T) {
	h := newHarness(t)
	path := h.ts.URL + "/api/v1/organization"
	const acme = `{"name":"Acme","policy":{"maintainersEdit":true}`
	if status, body := do(t, h.login(t, ana), http.MethodPut, path, acme+"}", csrf); status != http.StatusForbidden {
		t.Errorf("mudar sem administrar: %d %s", status, body)
	}
	if status, body := do(t, h.login(t, ops), http.MethodPut, path, acme+"}", csrf); status != http.StatusOK || !strings.HasPrefix(body, acme+`,"revision":"`) {
		t.Errorf("mudar: %d %s", status, body)
	}
	if status, body := do(t, h.login(t, ana), http.MethodGet, path, "", nil); status != http.StatusOK || !strings.HasPrefix(body, acme+`,"revision":"`) {
		t.Errorf("ler: %d %s", status, body)
	}
}
