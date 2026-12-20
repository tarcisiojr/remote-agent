// Package scm reúne o que os conectores de GitLab e GitHub têm em comum: a
// chamada HTTP, o pedido de MR/PR e a comparação de hosts que decide de qual
// conta é um repositório.
package scm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrUnauthorized indica token inválido ou sem permissão.
var ErrUnauthorized = errors.New("token inválido ou sem permissão")

// MergeRequest é o pedido de abertura de MR (GitLab) ou PR (GitHub).
type MergeRequest struct {
	SourceBranch string `json:"sourceBranch"`
	TargetBranch string `json:"targetBranch"`
	Title        string `json:"title"`
	Description  string `json:"description"`
}

// Estados de uma issue.
const (
	IssueOpen   = "open"
	IssueClosed = "closed"
)

// IssueChange é o que muda numa issue; campos vazios ficam como estão.
type IssueChange struct {
	State        string
	AddLabels    []string
	RemoveLabels []string
}

// CreatedMR é o MR ou PR aberto.
type CreatedMR struct {
	IID    int    `json:"iid"`
	WebURL string `json:"webUrl"`
}

// Caller faz chamadas JSON à API de um SCM.
type Caller struct {
	name         string
	http         *http.Client
	errorMessage func(body []byte) string
}

// NewCaller cria o Caller. name aparece nas mensagens de erro e errorMessage
// extrai o motivo do corpo de uma resposta de erro. client nil usa o padrão.
func NewCaller(name string, client *http.Client, errorMessage func([]byte) string) *Caller {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	own := *client
	own.CheckRedirect = sameHostRedirect
	return &Caller{name: name, http: &own, errorMessage: errorMessage}
}

// sameHostRedirect impede que um redirecionamento leve o token a outro host ou
// a uma conexão sem TLS: o Go repassa cabeçalhos próprios, como PRIVATE-TOKEN.
func sameHostRedirect(req *http.Request, via []*http.Request) error {
	first := via[0].URL
	if !strings.EqualFold(req.URL.Host, first.Host) || req.URL.Scheme != first.Scheme {
		return errors.New("redirecionamento para outro endereço recusado")
	}
	if len(via) >= 5 {
		return errors.New("redirecionamentos demais")
	}
	return nil
}

// maxErrorBody limita quanto de uma resposta de erro é lido.
const maxErrorBody = 64 << 10

// Do envia body como JSON (se houver) e decodifica a resposta em out (se houver).
func (c *Caller) Do(ctx context.Context, method, endpoint string, header http.Header, body, out any) error {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, &buf)
	if err != nil {
		return err
	}
	req.Header = header.Clone()
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s indisponível: %w", c.name, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 300:
		var raw bytes.Buffer
		_, _ = raw.ReadFrom(io.LimitReader(resp.Body, maxErrorBody))
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			// O motivo separa token vencido, permissão que falta e limite de uso.
			return fmt.Errorf("%w (%s respondeu %d: %s)", ErrUnauthorized, c.name, resp.StatusCode, c.errorMessage(raw.Bytes()))
		}
		return fmt.Errorf("%s respondeu %d: %s", c.name, resp.StatusCode, c.errorMessage(raw.Bytes()))
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// ValidBaseURL aceita só o endereço HTTPS de um servidor, sem caminho nem
// credencial (ou http://127.0.0.1, para testes locais).
func ValidBaseURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && u.Hostname() == "127.0.0.1"
}

// host devolve o host em minúsculas, sem a porta quando ela é a padrão.
func host(u *url.URL) string {
	h := strings.ToLower(u.Host)
	if u.Scheme == "https" {
		h = strings.TrimSuffix(h, ":443")
	}
	return h
}

// SameHost informa se o repositório fica no servidor de base. É o que decide
// qual credencial uma sandbox pode receber: na dúvida, responde false.
func SameHost(repoURL, base string) bool {
	r, err1 := url.Parse(repoURL)
	b, err2 := url.Parse(base)
	return err1 == nil && err2 == nil && r.Host != "" && host(r) == host(b)
}

// ProjectPath extrai "grupo/projeto" de uma URL de repositório HTTPS,
// conferindo que ela é do mesmo servidor da credencial.
func ProjectPath(repoURL, base string) (string, error) {
	r, err := url.Parse(repoURL)
	if err != nil || r.Host == "" {
		return "", fmt.Errorf("URL de repositório inválida: %q", repoURL)
	}
	if !SameHost(repoURL, base) {
		return "", fmt.Errorf("o repositório (%s) não é do servidor configurado (%s)", r.Host, base)
	}
	path := strings.TrimSuffix(strings.Trim(r.Path, "/"), ".git")
	if strings.Count(path, "/") < 1 {
		return "", fmt.Errorf("URL de repositório sem grupo/projeto: %q", repoURL)
	}
	return path, nil
}
