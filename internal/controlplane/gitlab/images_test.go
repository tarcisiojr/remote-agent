package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

func TestQuemVeAImagemNoGitLab(t *testing.T) {
	for reply, want := range map[string]scm.Audience{
		`{"visibility":"private","enforce_auth_checks_on_uploads":true}`:  scm.AudienceProject,
		`{"visibility":"internal","enforce_auth_checks_on_uploads":true}`: scm.AudienceInternal,
		`{"visibility":"private","enforce_auth_checks_on_uploads":false}`: scm.AudienceLink,
		`{"visibility":"internal"}`:                                       scm.AudienceLink,
		`{"visibility":"public","enforce_auth_checks_on_uploads":true}`:   scm.AudiencePublic,
		`{}`: scm.AudiencePublic,
	} {
		c, base, _ := reviewServer(t, map[string]string{"GET ": reply})
		if got, err := c.ImageAudience(context.Background(), base, "tok", "g/p"); err != nil || got != want {
			t.Errorf("%s: %q %v", reply, got, err)
		}
	}
	c, base, _ := reviewServer(t, nil)
	if got, err := c.ImageAudience(context.Background(), base, "tok", "g/p"); scm.StatusOf(err) != http.StatusNotFound || got != "" {
		t.Errorf("sem acesso ao projeto: %q %v", got, err)
	}
}

func TestEnviarImagemAoGitLab(t *testing.T) {
	ctx := context.Background()
	good := "/uploads/" + strings.Repeat("a", 32) + "/print-1.png"
	img := scm.Image{Name: "print-1.png", MediaType: "image/png", Data: []byte("os pontos")}
	send := func(address string) (string, string, error) {
		// O markdown é do servidor: quem monta o do comentário é a plataforma.
		reply, _ := json.Marshal(map[string]string{"url": address, "markdown": "![x](https://example.com/outro)"})
		c, base, calls := reviewServer(t, map[string]string{"POST /uploads": string(reply), "DELETE " + address: ""})
		got, err := c.UploadImage(ctx, base, "tok", "g/p", img)
		if err == nil {
			err = c.DropImage(ctx, base, "tok", "g/p", got)
		}
		return got, strings.Join(*calls, "\n"), err
	}
	got, sent, err := send(good)
	if err != nil || got != good || !strings.Contains(sent, `form-data; name="file"; filename="print-1.png"`) || !strings.Contains(sent, "Content-Type: image/png\r\n\r\nos pontos\r\n") || !strings.Contains(sent, "DELETE "+good) {
		t.Errorf("envio: %q %v\n%s", got, err, sent)
	}
	for _, bad := range []string{"", "https://example.com/x.png", good + ") ![y](https://example.com", "/uploads/../../admin/x.png", "/uploads/" + strings.Repeat("a", 32) + "/../x"} {
		if got, _, err := send(bad); !errors.Is(err, scm.ErrUploadAddress) || got != "" {
			t.Errorf("%q: %q %v", bad, got, err)
		}
	}
	c, base, _ := reviewServer(t, nil)
	if _, err := c.UploadImage(ctx, base, "tok", "g/p", img); scm.StatusOf(err) != http.StatusNotFound {
		t.Errorf("recusado: %v", err)
	}
	if err := c.DropImage(ctx, base, "tok", "g/p", "/issues/1"); !errors.Is(err, scm.ErrUploadAddress) {
		t.Errorf("só apaga envios: %v", err)
	}
}
