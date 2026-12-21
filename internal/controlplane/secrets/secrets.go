// Package secrets guarda os segredos dos usuários (variáveis de ambiente das
// sandboxes e credenciais de SCM) num cofre compatível com a API KV v2 do
// OpenBao/Vault. Valores nunca voltam para a interface depois de gravados.
package secrets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	if resp.StatusCode == http.StatusNotFound {
		return resp.StatusCode, nil
	}
	if resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("cofre de segredos respondeu %d", resp.StatusCode)
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		return resp.StatusCode, json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode, nil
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

func scmPath(userID, provider string) string { return "users/" + userID + "/" + provider }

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

// Account devolve a credencial da pessoa num servidor de código e o nome de usuário dele lá.
func (s *Store) Account(ctx context.Context, provider, userID string) (cred cp.GitCredential, username string, ok bool, err error) {
	data, err := s.kv.Read(ctx, scmPath(userID, provider))
	if err != nil || data["token"] == "" {
		return cp.GitCredential{}, "", false, err
	}
	return cp.GitCredential{BaseURL: data["baseUrl"], Token: data["token"]}, data["username"], true, nil
}

// SetCredential grava a credencial do usuário no SCM.
func (s *Store) SetCredential(ctx context.Context, provider, userID string, cred cp.GitCredential, username string) error {
	return s.kv.Write(ctx, scmPath(userID, provider), map[string]string{
		"baseUrl": cred.BaseURL, "token": cred.Token, "username": username,
	})
}

// DeleteCredential remove a credencial do usuário no SCM.
func (s *Store) DeleteCredential(ctx context.Context, provider, userID string) error {
	return s.kv.Delete(ctx, scmPath(userID, provider))
}
