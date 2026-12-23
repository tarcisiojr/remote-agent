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
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// ErrUnauthorized indica token inválido ou sem permissão.
var ErrUnauthorized = errors.New("token inválido ou sem permissão")

// ErrRateLimited indica que o servidor pediu para esperar.
var ErrRateLimited = errors.New("limite de uso do servidor atingido")

// MergeRequest é o pedido de abertura de MR (GitLab) ou PR (GitHub).
type MergeRequest struct {
	SourceBranch string `json:"sourceBranch"`
	TargetBranch string `json:"targetBranch"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	// ByAgent diz que o texto é de um agente: nada nele vira comando do servidor.
	ByAgent bool `json:"-"`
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
// a uma conexão sem TLS.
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

// HTTPError é uma resposta de erro do servidor. Com 401 e 403, errors.Is a
// reconhece como ErrUnauthorized.
type HTTPError struct {
	Server  string
	Status  int
	Message string
	// Code é o campo error do corpo, onde o OAuth diz o motivo.
	Code string
	// Retry é a hora em que o servidor aceita outro pedido, se ele disse.
	Retry time.Time
}

func (e *HTTPError) Error() string {
	if e.denied() {
		// O motivo separa token vencido, permissão que falta e limite de uso.
		return fmt.Sprintf("%s (%s respondeu %d: %s)", ErrUnauthorized, e.Server, e.Status, e.Message)
	}
	return fmt.Sprintf("%s respondeu %d: %s", e.Server, e.Status, e.Message)
}

func (e *HTTPError) denied() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden
}

// limited diz se foi o limite de uso: 429 ou, no GitHub, um 403 que o cita.
func (e *HTTPError) limited() bool {
	return e.Status == http.StatusTooManyRequests || e.Status == http.StatusForbidden && strings.Contains(strings.ToLower(e.Message), "rate limit")
}

// Is faz errors.Is valer para ErrUnauthorized (401 e 403) e ErrRateLimited.
func (e *HTTPError) Is(target error) bool {
	return target == ErrUnauthorized && e.denied() || target == ErrRateLimited && e.limited()
}

// StatusOf devolve o código HTTP de um erro do servidor, ou 0.
func StatusOf(err error) int {
	var h *HTTPError
	if errors.As(err, &h) {
		return h.Status
	}
	return 0
}

// Do envia body como JSON (se houver) e decodifica a resposta em out (se houver).
func (c *Caller) Do(ctx context.Context, method, endpoint string, header http.Header, body, out any) error {
	_, err := c.DoHeader(ctx, method, endpoint, header, body, out)
	return err
}

// DoHeader é Do que devolve também os cabeçalhos de uma resposta de sucesso.
func (c *Caller) DoHeader(ctx context.Context, method, endpoint string, header http.Header, body, out any) (http.Header, error) {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return nil, err
		}
	}
	return c.send(ctx, method, endpoint, header, "application/json", &buf, out)
}

// DoFile envia um arquivo num formulário, no campo field, e decodifica a resposta em out.
func (c *Caller) DoFile(ctx context.Context, endpoint string, header http.Header, field string, file Image, out any) error {
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	part, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {fmt.Sprintf(`form-data; name=%q; filename=%q`, field, file.Name)}, "Content-Type": {file.MediaType},
	})
	if err == nil {
		_, err = part.Write(file.Data)
	}
	if err = errors.Join(err, form.Close()); err != nil {
		return err
	}
	_, err = c.send(ctx, http.MethodPost, endpoint, header, form.FormDataContentType(), &buf, out)
	return err
}

func (c *Caller) send(ctx context.Context, method, endpoint string, header http.Header, contentType string, body io.Reader, out any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header = header.Clone()
	req.Header.Set("Content-Type", contentType)
	resp, err := c.http.Do(req)
	var stopped *StoppedError
	if errors.As(err, &stopped) {
		return nil, stopped.Err
	}
	if err != nil {
		return nil, fmt.Errorf("%s indisponível: %w", c.name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var raw bytes.Buffer
		_, _ = raw.ReadFrom(io.LimitReader(resp.Body, maxErrorBody))
		return nil, &HTTPError{Server: c.name, Status: resp.StatusCode, Message: c.errorMessage(raw.Bytes()), Code: errorCode(raw.Bytes()), Retry: RetryTime(resp.Header, time.Now())}
	}
	if out != nil {
		return resp.Header, json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.Header, nil
}

func errorCode(body []byte) string {
	var e struct {
		Error any `json:"error"` // fora do OAuth, há servidores que mandam um objeto
	}
	_ = json.Unmarshal(body, &e)
	code, _ := e.Error.(string)
	return code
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

// NormalizeBaseURL escreve de um jeito só o endereço de um servidor: em
// minúsculas, sem barra no fim nem a porta padrão. raw já passou por ValidBaseURL.
func NormalizeBaseURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return u.Scheme + "://" + host(u)
}

// Host devolve o host de um endereço, em minúsculas e sem a porta padrão.
func Host(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return host(u)
}

// RepoPath é o caminho do repositório no servidor, sem ".git".
func RepoPath(repoURL string) string {
	u, err := url.Parse(repoURL)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
}

// repoSegment é um trecho do caminho de um repositório; "." e ".." não passam.
var repoSegment = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*$|^\.[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)

// CleanPath diz se o caminho, já decodificado, é só de nomes de grupos e
// repositórios: nada que o servidor possa entender como outro lugar.
func CleanPath(path string) bool {
	return !slices.ContainsFunc(strings.Split(path, "/"), func(s string) bool { return !repoSegment.MatchString(s) })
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
	path := RepoPath(repoURL)
	if strings.Count(path, "/") < 1 {
		return "", fmt.Errorf("URL de repositório sem grupo/projeto: %q", repoURL)
	}
	return path, nil
}

// MaxIssueComments é quantos comentários, os mais recentes, vêm com a issue.
const MaxIssueComments = 20

// Issue é o que se lê de uma issue para o agente.
type Issue struct {
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	State  string   `json:"state"` // IssueOpen ou IssueClosed
	Labels []string `json:"labels"`
	Author string   `json:"author"`
	URL    string   `json:"url"`
	// ClosedAt é quando ela fechou; zero, está aberta ou o servidor não disse.
	ClosedAt time.Time `json:"-"`
	// Comments são os mais recentes, do mais antigo ao mais novo, sem os
	// registros automáticos do servidor.
	Comments []IssueComment `json:"comments"`
}

// ClosingChange é um MR ou PR aberto que fecha uma issue.
type ClosingChange struct {
	Number    int
	URL       string
	CreatedAt time.Time
}

// IssueComment é um comentário de issue.
type IssueComment struct {
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
}
