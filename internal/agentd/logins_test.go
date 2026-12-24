package agentd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"remote-agents/internal/adapter"
	"remote-agents/internal/protocol"
)

const (
	orgA    = "11111111-1111-4111-8111-111111111111"
	personA = "22222222-2222-4222-8222-222222222222"
	secret  = "token-que-nao-pode-sair"
)

func claudeLogin(ids string) string {
	return `{"claudeAiOauth":{"accessToken":"` + secret + `","refreshToken":"` + secret + `"` + ids + `}}`
}

func TestDizerDeQueContaSaoOsLogins(t *testing.T) {
	claude, _ := adapter.ByID("claude")
	known := claudeLogin(`,"organizationUuid":"` + orgA + `","accountUuid":"` + personA + `"`)
	unknown := `[{"agent":"claude"}]`
	put := func(content string) func(t *testing.T, path string) {
		return func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, c := range map[string]struct {
		put  func(t *testing.T, path string)
		want string
	}{
		"com a conta":    {put(known), `[{"agent":"claude","account":"` + orgA + "/" + personA + `"}]`},
		"sem o id":       {put(claudeLogin("")), unknown},
		"id inventado":   {put(claudeLogin(`,"organizationUuid":"<b>oi</b>"`)), unknown},
		"não é JSON":     {put(secret), unknown},
		"sem login nele": {put(`{"outra":1}`), `[]`},
		"grande demais":  {put(known + strings.Repeat(" ", protocol.MaxProfileSize)), unknown},
		"não existe":     {func(*testing.T, string) {}, `[]`},
		"é um link": {func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "alvo")
			put(known)(t, target)
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}, unknown},
		"link que não leva a nada": {func(t *testing.T, path string) {
			if err := os.Symlink("/home/dev/.agent/login", path); err != nil {
				t.Fatal(err)
			}
		}, unknown},
		"é um FIFO": {func(t *testing.T, path string) {
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
		}, unknown},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, claude.LoginFile())
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			c.put(t, path)
			var out bytes.Buffer
			if err := RunLogins(dir, &out); err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimSpace(out.String()); got != c.want {
				t.Errorf("%s, esperado %s", got, c.want)
			}
			if strings.Contains(out.String(), secret) {
				t.Error("o token saiu")
			}
		})
	}
}

// Um link no lugar da pasta leva a um lugar no container da plataforma e a outro na sandbox.
func TestPastaDoLoginQueEUmLink(t *testing.T) {
	for name, target := range map[string]string{"que existe": t.TempDir(), "que não existe": "/home/dev/.agent/outra"} {
		dir := t.TempDir()
		if err := os.Symlink(target, filepath.Join(dir, "claude")); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := RunLogins(dir, &out); err != nil || strings.TrimSpace(out.String()) != `[{"agent":"claude"}]` {
			t.Errorf("%s: %s %v", name, out.String(), err)
		}
	}
	if err := RunLogins(filepath.Join(t.TempDir(), "nada"), &bytes.Buffer{}); err == nil {
		t.Error("sem a pasta, não dá para dizer")
	}
}
