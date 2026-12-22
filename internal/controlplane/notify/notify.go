// Package notify leva os avisos da plataforma para fora dela: hoje, para um
// espaço do Google Chat, pelo webhook de entrada que a própria pessoa cria.
package notify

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

// ErrInvalidWebhook indica um endereço que não é um webhook do Google Chat.
var ErrInvalidWebhook = errors.New("use o endereço do webhook de um espaço do Google Chat (https://chat.googleapis.com/v1/spaces/...)")

// chatHost é o único destino aceito aqui. Os endereços escolhidos por quem usa a
// plataforma passam pelo pacote webhooks, que confere cada conexão.
const chatHost = "chat.googleapis.com"

// ValidWebhook confere o endereço de um webhook de entrada do Google Chat.
func ValidWebhook(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != chatHost || u.User != nil ||
		!strings.HasPrefix(u.Path, "/v1/spaces/") || !strings.HasSuffix(u.Path, "/messages") || u.Fragment != "" {
		return ErrInvalidWebhook
	}
	q := u.Query()
	if q.Get("key") == "" || q.Get("token") == "" {
		return ErrInvalidWebhook
	}
	return nil
}

// Secrets guarda o webhook de cada pessoa; vazio, ela não recebe avisos.
type Secrets interface {
	ChatWebhook(ctx context.Context, userID string) (string, error)
}

// Chat envia mensagens ao Google Chat.
type Chat struct {
	Secrets Secrets
	Client  *http.Client
}

// New cria o envio para o Google Chat, sem seguir redirecionamentos.
func New(secrets Secrets) *Chat {
	return &Chat{Secrets: secrets, Client: &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Notify avisa a pessoa no espaço que ela escolheu; sem um, não faz nada.
func (c *Chat) Notify(ctx context.Context, userID, text string) error {
	webhook, err := c.Secrets.ChatWebhook(ctx, userID)
	if err != nil || webhook == "" {
		return err
	}
	return c.Send(ctx, webhook, text)
}

// Send publica text no espaço do webhook.
func (c *Chat) Send(ctx context.Context, webhook, text string) error {
	if err := ValidWebhook(webhook); err != nil {
		return err
	}
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhook, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	resp, err := c.Client.Do(req)
	if err != nil {
		// O erro traz o endereço, que tem a chave do webhook.
		return errors.New("o Google Chat não respondeu")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("o Google Chat recusou o aviso (%d): confira o webhook do espaço", resp.StatusCode)
	}
	return nil
}

// Plain põe o texto numa linha e tira os sinais com que o Google Chat monta
// links (<url|texto>): o que vem do agente não se passa por um link da
// plataforma.
func Plain(s string) string {
	return strings.NewReplacer("<", "‹", ">", "›", "|", "¦").Replace(strings.Join(strings.Fields(s), " "))
}

// Link monta um link do Google Chat.
func Link(url, text string) string { return "<" + url + "|" + Plain(text) + ">" }
