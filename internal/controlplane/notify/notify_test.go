package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const webhook = "https://chat.googleapis.com/v1/spaces/AAA/messages?key=k&token=t"

func TestWebhookDoGoogleChat(t *testing.T) {
	if err := ValidWebhook(webhook); err != nil {
		t.Fatalf("válido: %v", err)
	}
	for _, bad := range []string{
		"",
		"http://chat.googleapis.com/v1/spaces/AAA/messages?key=k&token=t",
		"https://evil.com/v1/spaces/AAA/messages?key=k&token=t",
		"https://chat.googleapis.com.evil.com/v1/spaces/AAA/messages?key=k&token=t",
		"https://user@chat.googleapis.com/v1/spaces/AAA/messages?key=k&token=t",
		"https://chat.googleapis.com/v1/users/AAA/messages?key=k&token=t",
		"https://chat.googleapis.com/v1/spaces/AAA/members?key=k&token=t",
		"https://chat.googleapis.com/v1/spaces/AAA/messages?key=k",
		"https://chat.googleapis.com/v1/spaces/AAA/messages?key=k&token=t#x",
		"https://chat.googleapis.com:8443/v1/spaces/AAA/messages?key=k&token=t",
		"%zz",
	} {
		if err := ValidWebhook(bad); !errors.Is(err, ErrInvalidWebhook) {
			t.Errorf("%q deveria ser recusado: %v", bad, err)
		}
	}
}

// toServer leva todo pedido ao servidor de teste, guardando o endereço pedido.
type toServer struct {
	target *url.URL
	asked  []string
}

func (s *toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	s.asked = append(s.asked, r.URL.String())
	r.URL.Scheme, r.URL.Host = s.target.Scheme, s.target.Host
	return http.DefaultTransport.RoundTrip(r)
}

type secrets map[string]string

func (s secrets) ChatWebhook(_ context.Context, userID string) (string, error) {
	if userID == "falha" {
		return "", errors.New("cofre fora")
	}
	return s[userID], nil
}

func chatServer(t *testing.T, status int) (*Chat, *toServer, *[]string) {
	t.Helper()
	var texts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Text string }
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json; charset=UTF-8" || json.NewDecoder(r.Body).Decode(&body) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		texts = append(texts, body.Text)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	rt := &toServer{target: target}
	c := New(secrets{"ana": webhook})
	c.Client.Transport = rt
	return c, rt, &texts
}

func TestAvisoNoGoogleChat(t *testing.T) {
	ctx := context.Background()
	c, rt, texts := chatServer(t, http.StatusOK)
	if err := c.Notify(ctx, "ana", "precisa de você"); err != nil {
		t.Fatal(err)
	}
	if len(*texts) != 1 || (*texts)[0] != "precisa de você" || rt.asked[0] != webhook {
		t.Fatalf("aviso: %v %v", *texts, rt.asked)
	}
	if err := c.Notify(ctx, "bia", "x"); err != nil || len(*texts) != 1 {
		t.Fatalf("sem webhook, nada: %v", err)
	}
	if err := c.Notify(ctx, "falha", "x"); err == nil {
		t.Fatal("o cofre fora deveria falhar")
	}
	if err := c.Send(ctx, "https://evil.com/x", "x"); !errors.Is(err, ErrInvalidWebhook) {
		t.Fatalf("só o Google Chat: %v", err)
	}
}

func TestGoogleChatRecusaOuNaoResponde(t *testing.T) {
	ctx := context.Background()
	c, _, _ := chatServer(t, http.StatusForbidden)
	if err := c.Send(ctx, webhook, "x"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("recusa: %v", err)
	}
	c.Client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("sem rede") })
	err := c.Send(ctx, webhook, "x")
	if err == nil || strings.Contains(err.Error(), "token=") {
		t.Fatalf("o erro não pode trazer a chave do webhook: %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTextoDoAgenteNaoViraLink(t *testing.T) {
	if got := Plain("  veja <https://evil|Abrir a sessão>\n agora "); got != "veja ‹https://evil¦Abrir a sessão› agora" {
		t.Fatalf("Plain: %q", got)
	}
	if got := Link("https://app/#/sandbox/x", "Abrir <a>"); got != "<https://app/#/sandbox/x|Abrir ‹a›>" {
		t.Fatalf("Link: %q", got)
	}
}
