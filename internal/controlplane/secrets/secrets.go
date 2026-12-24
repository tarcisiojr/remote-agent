// Package secrets guarda os segredos dos usuários (variáveis de ambiente das
// sandboxes e credenciais de SCM) num cofre compatível com a API KV v2 do
// OpenBao/Vault. Valores nunca voltam para a interface depois de gravados.
package secrets

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	cp "remote-agents/internal/controlplane"
)

// KV é um cofre chave-valor por caminho.
type KV interface {
	Read(ctx context.Context, path string) (map[string]string, error)
	Write(ctx context.Context, path string, data map[string]string) error
	// Create grava só se não há nada no caminho; false diz que já havia.
	Create(ctx context.Context, path string, data map[string]string) (bool, error)
	Delete(ctx context.Context, path string) error
}

// Vault fala com o motor KV v2 do OpenBao (ou Vault) por HTTP.
type Vault struct {
	base   string
	token  string
	mount  string
	prefix string
	client *http.Client
}

// NewVault cria o cliente; os segredos ficam em <mount>/data/<prefix>/...
func NewVault(base, token string) *Vault {
	return &Vault{
		base: strings.TrimRight(base, "/"), token: token, mount: "secret", prefix: "remote-agents",
		client: &http.Client{Timeout: 5 * time.Second},
	}
}

func (v *Vault) url(kind, path string) string {
	return fmt.Sprintf("%s/v1/%s/%s/%s/%s", v.base, v.mount, kind, v.prefix, path)
}

// do faz um pedido ao cofre. O 404 só quer dizer "não existe" numa leitura e
// com a lista de erros vazia; com o motor KV fora do lugar, ou outro programa
// no endereço, ele também vem, e tratá-lo como vazio perderia segredos.
func (v *Vault) do(ctx context.Context, method, url string, body any, out any) (int, error) {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return 0, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, url, &buf)
	if err != nil {
		return 0, err
	}
	req.Header.Set("X-Vault-Token", v.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("cofre de segredos indisponível: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound && method == http.MethodGet && nothingThere(resp.Body) {
		return resp.StatusCode, nil
	}
	if resp.StatusCode == http.StatusNotFound {
		return resp.StatusCode, fmt.Errorf("cofre de segredos respondeu 404: confira o endereço e se o motor KV v2 está em %s/", v.mount)
	}
	if resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("cofre de segredos respondeu %d", resp.StatusCode)
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		return resp.StatusCode, json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode, nil
}

// nothingThere diz se o corpo de um 404 é o do cofre para um caminho vazio.
func nothingThere(body io.Reader) bool {
	var reply map[string]json.RawMessage
	if json.NewDecoder(io.LimitReader(body, 64<<10)).Decode(&reply) != nil {
		return false
	}
	var errs []string
	raw, listed := reply["errors"]
	if listed {
		return json.Unmarshal(raw, &errs) == nil && len(errs) == 0
	}
	return reply["data"] != nil // uma versão apagada responde só com os metadados
}

// Renew estende a validade do token; sem isso ele expira e o cofre fica inacessível.
func (v *Vault) Renew(ctx context.Context) error {
	_, err := v.do(ctx, http.MethodPost, v.base+"/v1/auth/token/renew-self", map[string]any{}, nil)
	if err != nil {
		return fmt.Errorf("renovando o token do cofre: %w", err)
	}
	return nil
}

// KeepRenewed renova o token agora e a cada interval até ctx terminar.
// onError recebe as falhas; a próxima rodada tenta de novo.
func (v *Vault) KeepRenewed(ctx context.Context, interval time.Duration, onError func(error)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := v.Renew(ctx); err != nil && ctx.Err() == nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Read devolve os dados do caminho; caminho inexistente devolve mapa vazio.
func (v *Vault) Read(ctx context.Context, path string) (map[string]string, error) {
	var out struct {
		Data struct {
			Data map[string]string `json:"data"`
		} `json:"data"`
	}
	status, err := v.do(ctx, http.MethodGet, v.url("data", path), nil, &out)
	if err != nil {
		return nil, err
	}
	if status == http.StatusNotFound || out.Data.Data == nil {
		return map[string]string{}, nil
	}
	return out.Data.Data, nil
}

// Write grava uma nova versão do caminho.
func (v *Vault) Write(ctx context.Context, path string, data map[string]string) error {
	_, err := v.do(ctx, http.MethodPost, v.url("data", path), map[string]any{"data": data}, nil)
	return err
}

// Create grava a primeira versão do caminho. O KV v2 responde 400 à que não é a
// primeira, e o mesmo a um pedido malformado: quem chama lê o que há lá.
func (v *Vault) Create(ctx context.Context, path string, data map[string]string) (bool, error) {
	status, err := v.do(ctx, http.MethodPost, v.url("data", path), map[string]any{"data": data, "options": map[string]int{"cas": 0}}, nil)
	if status == http.StatusBadRequest {
		return false, nil
	}
	return err == nil, err
}

// Delete apaga o caminho e todas as versões.
func (v *Vault) Delete(ctx context.Context, path string) error {
	_, err := v.do(ctx, http.MethodDelete, v.url("metadata", path), nil, nil)
	return err
}

// Memory é um KV em memória, para testes e desenvolvimento sem cofre.
type Memory struct {
	mu   sync.Mutex
	data map[string]map[string]string
}

// NewMemory cria um KV vazio.
func NewMemory() *Memory { return &Memory{data: map[string]map[string]string{}} }

func (m *Memory) Read(_ context.Context, path string) (map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]string{}
	for k, v := range m.data[path] {
		out[k] = v
	}
	return out, nil
}

func (m *Memory) Write(_ context.Context, path string, data map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := map[string]string{}
	for k, v := range data {
		cp[k] = v
	}
	m.data[path] = cp
	return nil
}

func (m *Memory) Create(ctx context.Context, path string, data map[string]string) (bool, error) {
	if found, _ := m.Read(ctx, path); len(found) > 0 {
		return false, nil
	}
	return true, m.Write(ctx, path, data)
}

func (m *Memory) Delete(_ context.Context, path string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, path)
	return nil
}

// MaxValueSize limita o tamanho de cada segredo.
const MaxValueSize = 8 << 10

// ErrInvalid indica nome ou valor de segredo inválido.
var ErrInvalid = errors.New("segredo inválido")

// Store organiza os segredos por usuário e implementa cp.UserSecrets.
type Store struct{ kv KV }

// NewStore cria o Store sobre um KV.
func NewStore(kv KV) *Store { return &Store{kv: kv} }

var _ cp.UserSecrets = (*Store)(nil)

func envPath(userID string) string { return "users/" + userID + "/env" }

// Env devolve as variáveis de ambiente do usuário.
func (s *Store) Env(ctx context.Context, userID string) (map[string]string, error) {
	return s.kv.Read(ctx, envPath(userID))
}

// EnvNames devolve só os nomes (a interface nunca recebe os valores).
func (s *Store) EnvNames(ctx context.Context, userID string) ([]string, error) {
	env, err := s.Env(ctx, userID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(env))
	for k := range env {
		names = append(names, k)
	}
	sort.Strings(names)
	return names, nil
}

// SetEnv cria ou troca uma variável do usuário.
func (s *Store) SetEnv(ctx context.Context, userID, name, value string) error {
	if !cp.ValidEnvName(name) {
		return fmt.Errorf("%w: nome %q (use MAIÚSCULAS, números e _; alguns nomes são reservados)", ErrInvalid, name)
	}
	if len(value) > MaxValueSize {
		return fmt.Errorf("%w: valor passa de %d bytes", ErrInvalid, MaxValueSize)
	}
	env, err := s.Env(ctx, userID)
	if err != nil {
		return err
	}
	if _, has := env[name]; !has && len(env) >= cp.MaxOwnVariables {
		return fmt.Errorf("%w: são até %d variáveis por pessoa; apague uma que não se usa", ErrInvalid, cp.MaxOwnVariables)
	}
	env[name] = value
	return s.kv.Write(ctx, envPath(userID), env)
}

// DeleteEnv remove uma variável do usuário.
func (s *Store) DeleteEnv(ctx context.Context, userID, name string) error {
	env, err := s.Env(ctx, userID)
	if err != nil {
		return err
	}
	if _, ok := env[name]; !ok {
		return cp.ErrNotFound
	}
	delete(env, name)
	return s.kv.Write(ctx, envPath(userID), env)
}

func variablePath(id string) string { return "variables/" + id }

// variableData é o valor com a variável a que pertence.
func variableData(v cp.Variable, value string) map[string]string {
	return map[string]string{"value": value, "holder": v.Holder(), "repo": v.Repo, "name": v.Name}
}

// VariableValue devolve o valor da variável. Ele é gravado com o titular, o repositório e
// o nome: se não são os dela, é como se não houvesse um.
func (s *Store) VariableValue(ctx context.Context, v cp.Variable) (string, bool, error) {
	data, err := s.kv.Read(ctx, variablePath(v.ID))
	if err != nil || !maps.Equal(data, variableData(v, data["value"])) {
		return "", false, err
	}
	return data["value"], true, nil
}

// SetVariableValue grava o valor da variável.
func (s *Store) SetVariableValue(ctx context.Context, v cp.Variable, value string) error {
	return s.kv.Write(ctx, variablePath(v.ID), variableData(v, value))
}

// DeleteVariableValue apaga o valor e todas as versões dele.
func (s *Store) DeleteVariableValue(ctx context.Context, id string) error {
	return s.kv.Delete(ctx, variablePath(id))
}

func mcpPath(id string) string { return "mcp/" + id }

// mcpHeader separa os cabeçalhos do que diz a quem eles pertencem.
const mcpHeader = "header:"

// MCPHeaders devolve os cabeçalhos do servidor. Eles são gravados com o titular e com a
// origem do endereço: se não são os dele, ou falta algum, é como se não houvesse nenhum.
func (s *Store) MCPHeaders(ctx context.Context, srv cp.MCPServer) (map[string]string, bool, error) {
	data, err := s.kv.Read(ctx, mcpPath(srv.ID))
	if err != nil || data["holder"] != srv.Holder() || data["origin"] != srv.Origin() {
		return nil, false, err
	}
	out := map[string]string{}
	for _, name := range srv.Headers {
		value, ok := data[mcpHeader+name]
		if !ok {
			return nil, false, nil
		}
		out[name] = value
	}
	return out, true, nil
}

// SetMCPHeaders troca os cabeçalhos do servidor.
func (s *Store) SetMCPHeaders(ctx context.Context, srv cp.MCPServer, values map[string]string) error {
	data := map[string]string{"holder": srv.Holder(), "origin": srv.Origin()}
	for name, value := range values {
		data[mcpHeader+name] = value
	}
	return s.kv.Write(ctx, mcpPath(srv.ID), data)
}

// DeleteMCPHeaders apaga os cabeçalhos e todas as versões deles.
func (s *Store) DeleteMCPHeaders(ctx context.Context, id string) error {
	return s.kv.Delete(ctx, mcpPath(id))
}

// mcpAppPath e mcpLoginPath ficam sob mcp/, que o backup não leva.
func mcpAppPath(serverID string) string  { return "mcp/apps/" + serverID }
func mcpLoginPath(loginID string) string { return "mcp/logins/" + loginID }

// MCPApp devolve a plataforma como o servidor de login a conhece; vazia, não há cadastro. Ela é
// gravada com o endereço do servidor MCP: se é outro, é como se não houvesse.
func (s *Store) MCPApp(ctx context.Context, srv cp.MCPServer) (cp.MCPApp, error) {
	data, err := s.kv.Read(ctx, mcpAppPath(srv.ID))
	if err != nil || data["holder"] != srv.Holder() || data["url"] != srv.URL || srv.ClientID != "" && data["clientId"] != srv.ClientID {
		return cp.MCPApp{}, err
	}
	return cp.MCPApp{
		ID: data["clientId"], Secret: data["clientSecret"], Issuer: data["issuer"], Method: data["method"], Callback: data["callback"], ExpiresAt: readTime(data["expiresAt"]),
	}, nil
}

// SetMCPApp grava o cadastro da plataforma no servidor de login.
func (s *Store) SetMCPApp(ctx context.Context, srv cp.MCPServer, app cp.MCPApp) error {
	return s.kv.Write(ctx, mcpAppPath(srv.ID), map[string]string{
		"holder": srv.Holder(), "url": srv.URL, "clientId": app.ID, "clientSecret": app.Secret, "issuer": app.Issuer, "method": app.Method,
		"callback": app.Callback, "expiresAt": writeTime(app.ExpiresAt),
	})
}

// DeleteMCPApp apaga o cadastro.
func (s *Store) DeleteMCPApp(ctx context.Context, serverID string) error {
	return s.kv.Delete(ctx, mcpAppPath(serverID))
}

// mcpLoginData é a quem os tokens pertencem.
func mcpLoginData(l cp.MCPLogin) map[string]string {
	return map[string]string{"user": l.UserID, "server": l.ServerID, "url": l.URL, "issuer": l.Issuer}
}

// MCPGrant devolve os tokens da conexão; vazio, não há. Eles são gravados com a pessoa, o
// servidor, o endereço e o servidor de login: se não são os dela, é como se não houvesse.
func (s *Store) MCPGrant(ctx context.Context, l cp.MCPLogin) (cp.MCPGrant, error) {
	data, err := s.kv.Read(ctx, mcpLoginPath(l.ID))
	if err != nil {
		return cp.MCPGrant{}, err
	}
	for name, value := range mcpLoginData(l) {
		if data[name] != value {
			return cp.MCPGrant{}, nil
		}
	}
	return cp.MCPGrant{
		Access: data["access"], Refresh: data["refresh"], RenewAt: readTime(data["renewAt"]), ExpiresAt: readTime(data["expiresAt"]),
		ClientID: data["clientId"], Resource: data["resource"], TokenURL: data["tokenUrl"], RevokeURL: data["revokeUrl"],
	}, nil
}

// SetMCPGrant grava os tokens da conexão.
func (s *Store) SetMCPGrant(ctx context.Context, l cp.MCPLogin, g cp.MCPGrant) error {
	data := mcpLoginData(l)
	maps.Copy(data, map[string]string{
		"access": g.Access, "refresh": g.Refresh, "renewAt": writeTime(g.RenewAt), "expiresAt": writeTime(g.ExpiresAt),
		"clientId": g.ClientID, "resource": g.Resource, "tokenUrl": g.TokenURL, "revokeUrl": g.RevokeURL,
	})
	return s.kv.Write(ctx, mcpLoginPath(l.ID), data)
}

// DeleteMCPGrant apaga os tokens e todas as versões deles.
func (s *Store) DeleteMCPGrant(ctx context.Context, loginID string) error {
	return s.kv.Delete(ctx, mcpLoginPath(loginID))
}

func readTime(s string) time.Time {
	at, _ := time.Parse(time.RFC3339, s)
	return at
}

// writeTime escreve vazio para o zero.
func writeTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(time.RFC3339)
}

func notifyPath(userID string) string { return "users/" + userID + "/notify" }

// ChatWebhook devolve o webhook do Google Chat em que a pessoa recebe os
// avisos; vazio se ela não escolheu um.
func (s *Store) ChatWebhook(ctx context.Context, userID string) (string, error) {
	data, err := s.kv.Read(ctx, notifyPath(userID))
	return data["googleChat"], err
}

// SetChatWebhook grava o webhook do Google Chat da pessoa.
func (s *Store) SetChatWebhook(ctx context.Context, userID, webhook string) error {
	return s.kv.Write(ctx, notifyPath(userID), map[string]string{"googleChat": webhook})
}

// DeleteChatWebhook para os avisos da pessoa no Google Chat.
func (s *Store) DeleteChatWebhook(ctx context.Context, userID string) error {
	return s.kv.Delete(ctx, notifyPath(userID))
}

func chatPath(service string) string { return "chat/" + service }

// ChatSecrets devolve os segredos do canal de um serviço de chat; vazio se não há.
func (s *Store) ChatSecrets(ctx context.Context, service string) (map[string]string, error) {
	return s.kv.Read(ctx, chatPath(service))
}

// SetChatSecrets troca os segredos do canal.
func (s *Store) SetChatSecrets(ctx context.Context, service string, values map[string]string) error {
	return s.kv.Write(ctx, chatPath(service), values)
}

// DeleteChatSecrets apaga os segredos do canal e todas as versões deles.
func (s *Store) DeleteChatSecrets(ctx context.Context, service string) error {
	return s.kv.Delete(ctx, chatPath(service))
}

func loginPath(providerID string) string { return "login/" + providerID }

// LoginSecret devolve o segredo do client de um provedor de login.
func (s *Store) LoginSecret(ctx context.Context, providerID string) (string, error) {
	data, err := s.kv.Read(ctx, loginPath(providerID))
	return data["clientSecret"], err
}

// SetLoginSecret grava o segredo do client de um provedor de login.
func (s *Store) SetLoginSecret(ctx context.Context, providerID, secret string) error {
	return s.kv.Write(ctx, loginPath(providerID), map[string]string{"clientSecret": secret})
}

// DeleteLoginSecret apaga o segredo do client de um provedor de login.
func (s *Store) DeleteLoginSecret(ctx context.Context, providerID string) error {
	return s.kv.Delete(ctx, loginPath(providerID))
}

func factorPath(id string) string { return "second-factor/" + id }

// FactorSecret devolve a chave de um segundo fator. Ela é gravada com a pessoa: se não é a
// dela, é como se não houvesse uma.
func (s *Store) FactorSecret(ctx context.Context, f cp.SecondFactor) (string, error) {
	data, err := s.kv.Read(ctx, factorPath(f.ID))
	if err != nil || data["user"] != f.UserID {
		return "", err
	}
	return data["secret"], nil
}

// SetFactorSecret grava a chave de um segundo fator.
func (s *Store) SetFactorSecret(ctx context.Context, f cp.SecondFactor, secret string) error {
	return s.kv.Write(ctx, factorPath(f.ID), map[string]string{"user": f.UserID, "secret": secret})
}

// DeleteFactorSecret apaga a chave de um segundo fator.
func (s *Store) DeleteFactorSecret(ctx context.Context, id string) error {
	return s.kv.Delete(ctx, factorPath(id))
}

func connectionPath(id string) string { return "connections/" + id }

// ConnectionToken devolve o token da conta. Ele é gravado com o servidor e o
// usuário a que pertence: se não são os da conta, devolve vazio, para um token
// nunca ir a outro endereço nem agir como outra pessoa.
func (s *Store) ConnectionToken(ctx context.Context, c cp.Connection) (string, error) {
	data, err := s.kv.Read(ctx, connectionPath(c.ID))
	if err != nil || !belongs(data, c) {
		return "", err
	}
	return data["token"], nil
}

// belongs diz se a credencial é do servidor, do usuário e da aplicação da conta.
func belongs(data map[string]string, c cp.Connection) bool {
	return data["baseUrl"] == c.BaseURL && data["username"] == c.Username && data["appId"] == c.AppID
}

// ConnectionGrant devolve os tokens da conta conectada por uma aplicação; vazio
// se não há, com o mesmo cuidado de ConnectionToken.
func (s *Store) ConnectionGrant(ctx context.Context, c cp.Connection) (cp.CodeGrant, error) {
	data, err := s.kv.Read(ctx, connectionPath(c.ID))
	if err != nil || !belongs(data, c) {
		return cp.CodeGrant{}, err
	}
	renewAt, _ := time.Parse(time.RFC3339, data["renewAt"])
	expiresAt, _ := time.Parse(time.RFC3339, data["expiresAt"])
	return cp.CodeGrant{AppID: c.AppID, Access: data["token"], Refresh: data["refresh"], RenewAt: renewAt, ExpiresAt: expiresAt}, nil
}

// SetConnectionGrant grava os tokens da conta conectada por uma aplicação.
func (s *Store) SetConnectionGrant(ctx context.Context, c cp.Connection, g cp.CodeGrant) error {
	return s.kv.Write(ctx, connectionPath(c.ID), map[string]string{
		"token": g.Access, "refresh": g.Refresh, "appId": g.AppID, "baseUrl": c.BaseURL, "username": c.Username,
		"renewAt": g.RenewAt.UTC().Format(time.RFC3339), "expiresAt": g.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

func codeAppPath(id string) string { return "code-apps/" + id }

// CodeAppSecret devolve o segredo da aplicação de um servidor de código.
func (s *Store) CodeAppSecret(ctx context.Context, id string) (string, error) {
	data, err := s.kv.Read(ctx, codeAppPath(id))
	return data["clientSecret"], err
}

// SetCodeAppSecret grava o segredo da aplicação.
func (s *Store) SetCodeAppSecret(ctx context.Context, id, secret string) error {
	return s.kv.Write(ctx, codeAppPath(id), map[string]string{"clientSecret": secret})
}

// DeleteCodeAppSecret apaga o segredo da aplicação.
func (s *Store) DeleteCodeAppSecret(ctx context.Context, id string) error {
	return s.kv.Delete(ctx, codeAppPath(id))
}

func codeAppKeyPath(id string) string { return "code-app-keys/" + id }

// CodeAppKey devolve a chave privada do GitHub App; vazia se não há uma.
func (s *Store) CodeAppKey(ctx context.Context, id string) (string, error) {
	data, err := s.kv.Read(ctx, codeAppKeyPath(id))
	return data["privateKey"], err
}

// SetCodeAppKey grava a chave privada do GitHub App.
func (s *Store) SetCodeAppKey(ctx context.Context, id, key string) error {
	return s.kv.Write(ctx, codeAppKeyPath(id), map[string]string{"privateKey": key})
}

// DeleteCodeAppKey apaga a chave privada do GitHub App.
func (s *Store) DeleteCodeAppKey(ctx context.Context, id string) error {
	return s.kv.Delete(ctx, codeAppKeyPath(id))
}

// SetConnectionToken grava o token da conta.
func (s *Store) SetConnectionToken(ctx context.Context, c cp.Connection, token string) error {
	return s.kv.Write(ctx, connectionPath(c.ID), map[string]string{"token": token, "baseUrl": c.BaseURL, "username": c.Username})
}

// DeleteConnectionToken apaga o token da conta.
func (s *Store) DeleteConnectionToken(ctx context.Context, id string) error {
	return s.kv.Delete(ctx, connectionPath(id))
}

// legacyPath é onde ficava a única conta da pessoa em cada servidor de código.
func legacyPath(userID, provider string) string { return "users/" + userID + "/" + provider }

// Reachable lê um caminho sem dados, só para saber se o cofre responde.
func (s *Store) Reachable(ctx context.Context) error {
	_, err := s.kv.Read(ctx, "health")
	return err
}

// LegacyAccount devolve a conta gravada antes de haver várias por servidor;
// sem token, não há uma.
func (s *Store) LegacyAccount(ctx context.Context, userID, provider string) (cp.GitAccount, error) {
	data, err := s.kv.Read(ctx, legacyPath(userID, provider))
	if err != nil {
		return cp.GitAccount{}, err
	}
	return cp.GitAccount{Token: data["token"], Connection: cp.Connection{
		OwnerID: userID, Provider: provider, BaseURL: data["baseUrl"], Username: data["username"],
	}}, nil
}

// DeleteLegacyAccount apaga a conta antiga.
func (s *Store) DeleteLegacyAccount(ctx context.Context, userID, provider string) error {
	return s.kv.Delete(ctx, legacyPath(userID, provider))
}

func webhookPath(webhookID string) string { return "webhooks/" + webhookID }

// WebhookSecret devolve o segredo que assina as entregas do webhook; vazio se
// ele não tem um.
func (s *Store) WebhookSecret(ctx context.Context, webhookID string) (cp.WebhookSecret, error) {
	data, err := s.kv.Read(ctx, webhookPath(webhookID))
	if err != nil {
		return cp.WebhookSecret{}, err
	}
	until, _ := time.Parse(time.RFC3339, data["previousUntil"])
	return cp.WebhookSecret{Current: data["current"], Previous: data["previous"], PreviousUntil: until}, nil
}

// SetWebhookSecret grava o segredo do webhook.
func (s *Store) SetWebhookSecret(ctx context.Context, webhookID string, secret cp.WebhookSecret) error {
	data := map[string]string{"current": secret.Current}
	if secret.Previous != "" {
		data["previous"], data["previousUntil"] = secret.Previous, secret.PreviousUntil.UTC().Format(time.RFC3339)
	}
	return s.kv.Write(ctx, webhookPath(webhookID), data)
}

// DeleteWebhookSecret apaga o segredo do webhook.
func (s *Store) DeleteWebhookSecret(ctx context.Context, webhookID string) error {
	return s.kv.Delete(ctx, webhookPath(webhookID))
}

// signingKeyPath guarda a chave que assina as imagens.
const signingKeyPath = "platform/image-signing"

// SigningKey devolve a chave que assina as imagens; Current vazio se não há uma.
func (s *Store) SigningKey(ctx context.Context) (cp.SigningKey, error) {
	data, err := s.kv.Read(ctx, signingKeyPath)
	if err != nil {
		return cp.SigningKey{}, err
	}
	until, _ := time.Parse(time.RFC3339, data["previousUntil"])
	return cp.SigningKey{Current: data["current"], Previous: data["previous"], PreviousUntil: until, Adopted: data["adopted"] == "true"}, nil
}

// CreateSigningKey grava a primeira chave; false diz que outra partida já a criou.
func (s *Store) CreateSigningKey(ctx context.Context, key cp.SigningKey) (bool, error) {
	return s.kv.Create(ctx, signingKeyPath, signingKeyData(key))
}

// SetSigningKey troca a chave.
func (s *Store) SetSigningKey(ctx context.Context, key cp.SigningKey) error {
	return s.kv.Write(ctx, signingKeyPath, signingKeyData(key))
}

func signingKeyData(key cp.SigningKey) map[string]string {
	data := map[string]string{"current": key.Current}
	if key.Previous != "" {
		data["previous"], data["previousUntil"] = key.Previous, key.PreviousUntil.UTC().Format(time.RFC3339)
	}
	if key.Adopted {
		data["adopted"] = "true"
	}
	return data
}

// recordingsPath guarda a chave que cifra as gravações das sessões. Fica fora do backup
// (scripts/backup/cofre.py), como as gravações.
const recordingsPath = "recordings/key"

// RecordingKey devolve a chave das gravações; vazia, ainda não há uma.
func (s *Store) RecordingKey(ctx context.Context) ([]byte, error) {
	data, err := s.kv.Read(ctx, recordingsPath)
	if err != nil || data["key"] == "" {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(data["key"])
	if err != nil {
		return nil, fmt.Errorf("a chave das gravações no cofre não é válida: %w", err)
	}
	return key, nil
}

// CreateRecordingKey grava a primeira chave; false diz que outra partida já a criou.
func (s *Store) CreateRecordingKey(ctx context.Context, key []byte) (bool, error) {
	return s.kv.Create(ctx, recordingsPath, map[string]string{"key": base64.StdEncoding.EncodeToString(key)})
}
