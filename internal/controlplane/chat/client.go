package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"remote-agents/internal/controlplane/outbound"
)

// maxAnswer é o quanto se lê da resposta de um serviço.
const maxAnswer = 256 << 10

// NewClient cria o cliente HTTP dos adaptadores: não segue redirecionamento, que levaria a
// credencial a outro endereço. transport nil é o padrão, com o proxy do ambiente.
func NewClient(transport http.RoundTripper) *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: transport, CheckRedirect: outbound.NoRedirect}
}

// Call faz um pedido em JSON com a credencial no cabeçalho e lê a resposta em out. O erro
// nunca traz o endereço nem o que o serviço respondeu; status é 0 se ele não respondeu.
func Call(ctx context.Context, client *http.Client, method, url, token string, body, out any) (status int, err error) {
	var payload io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		payload = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, payload)
	if err != nil {
		return 0, ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := client.Do(req)
	if err != nil {
		return 0, ErrUnavailable
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if resp.StatusCode == http.StatusTooManyRequests {
		seconds, _ := strconv.Atoi(resp.Header.Get("Retry-After")) // uma data, ou nada, vira 0
		return resp.StatusCode, &Busy{After: time.Duration(min(max(seconds, 0), 3600)) * time.Second}
	}
	if err != nil || resp.StatusCode >= http.StatusInternalServerError {
		return resp.StatusCode, ErrUnavailable
	}
	if err := json.Unmarshal(raw, out); err != nil && resp.StatusCode < http.StatusMultipleChoices {
		return resp.StatusCode, ErrUnavailable // um proxy no caminho, por exemplo
	}
	return resp.StatusCode, nil
}

// Format monta o texto de uma mensagem com o que é próprio do serviço: escape neutraliza um
// texto, bold o destaca e link escreve um endereço da plataforma. O que o agente disse vai
// com ">" em cada linha: não se passa por texto da plataforma.
func (m Message) Format(escape func(string) string, bold func(string) string, link func(Link) string) string {
	var parts []string
	if m.Title != "" {
		parts = append(parts, bold(escape(m.Title)))
	}
	if m.Text != "" {
		parts = append(parts, escape(m.Text))
	}
	if m.Quote != "" {
		parts = append(parts, "> "+strings.ReplaceAll(escape(m.Quote), "\n", "\n> "))
	}
	for _, l := range m.Links {
		parts = append(parts, link(l))
	}
	return strings.Join(parts, "\n")
}
