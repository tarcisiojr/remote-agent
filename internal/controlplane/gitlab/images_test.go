package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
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

// O token do OAuth não vale em PRIVATE-TOKEN, também no envio, que não passa pelo mesmo caminho.
func TestEnviarImagemComAContaDoOAuth(t *testing.T) {
	address := "/uploads/" + strings.Repeat("a", 32) + "/print-1.png"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t" || r.Header.Get("PRIVATE-TOKEN") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"url": address})
	}))
	defer ts.Close()
	got, err := NewWithHTTP(ts.Client()).UploadImage(context.Background(), ts.URL, "t", "g/p", scm.Image{Name: "print-1.png", MediaType: "image/png", Data: []byte("x")})
	if err != nil || got != address {
		t.Errorf("%q %v", got, err)
	}
}

func TestMRsDoBranchNoGitLab(t *testing.T) {
	ctx := context.Background()
	var query url.Values
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		_, _ = w.Write([]byte(`[
			{"iid":9,"title":"Muda a loja","web_url":"https://gitlab.com/g/p/-/merge_requests/9","source_branch":"agent/x","source_project_id":1,"target_project_id":1},
			{"iid":8,"source_branch":"agent/x","source_project_id":2,"target_project_id":1}]`))
	}))
	defer ts.Close()
	c := NewWithHTTP(ts.Client())
	list, err := c.OpenChanges(ctx, ts.URL, "tok", "g/p", "agent/x&state=all")
	if err != nil || len(list) != 2 || list[0].IID != 9 || list[0].Title != "Muda a loja" || !list[0].Open || list[0].Fork || !list[1].Fork {
		t.Errorf("abertos: %+v %v", list, err)
	}
	if query.Get("source_branch") != "agent/x&state=all" || query.Get("state") != "opened" {
		t.Errorf("o branch não muda a consulta: %v", query)
	}
	if got := c.ChangePath("g/p", 9); got != "g/p/-/merge_requests/9" {
		t.Errorf("caminho: %s", got)
	}
	c, base, _ := reviewServer(t, nil)
	if _, err := c.OpenChanges(ctx, base, "tok", "g/p", "x"); scm.StatusOf(err) != http.StatusNotFound {
		t.Errorf("sem acesso: %v", err)
	}
}

func TestProcurarOEnvioNosComentarios(t *testing.T) {
	ctx := context.Background()
	page := "[" + strings.TrimSuffix(strings.Repeat(`{"body":"outro"},`, 100), ",") + "]"
	for name, c := range map[string]struct {
		pages []string
		found bool
		fails bool
	}{
		"na segunda página":  {[]string{page, `[{"body":"![x](/uploads/a/b.png)"}]`}, true, false},
		"em nenhuma":         {[]string{page, `[]`}, false, false},
		"sem acesso":         {[]string{page}, false, true},
		"comentários demais": {slices.Repeat([]string{page}, 11), false, true},
	} {
		asked := 0
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if asked++; asked > len(c.pages) || r.URL.Query().Get("page") != strconv.Itoa(asked) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(c.pages[asked-1]))
		}))
		found, err := NewWithHTTP(ts.Client()).Mentions(ctx, ts.URL, "tok", "g/p", 9, "/uploads/a/b.png")
		ts.Close()
		if found != c.found || (err != nil) != c.fails {
			t.Errorf("%s: %v %v", name, found, err)
		}
	}
}
