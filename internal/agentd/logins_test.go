package agentd

import (
	"bytes"
	"errors"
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
	unknown, odd := `[{"agent":"claude"}]`, `[{"agent":"claude","odd":true}]`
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
		"com a conta":          {put(known), `[{"agent":"claude","account":"` + orgA + "/" + personA + `"}]`},
		"sem o id":             {put(claudeLogin("")), unknown},
		"id inventado":         {put(claudeLogin(`,"organizationUuid":"<b>oi</b>"`)), unknown},
		"chave em outra caixa": {put(strings.TrimSuffix(known, "}") + `,"claudeaioauth":null}`), unknown},
		"não é JSON":           {put(secret), unknown},
		"sem login nele":       {put(`{"outra":1}`), `[]`},
		"grande demais":        {put(known + strings.Repeat(" ", protocol.MaxProfileSize)), odd},
		"não existe":           {func(*testing.T, string) {}, `[]`},
		"é um link": {func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "alvo")
			put(known)(t, target)
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
		}, odd},
		"link que não leva a nada": {func(t *testing.T, path string) {
			if err := os.Symlink("/home/dev/.agent/login", path); err != nil {
				t.Fatal(err)
			}
		}, odd},
		"é um FIFO": {func(t *testing.T, path string) {
			if err := syscall.Mkfifo(path, 0o600); err != nil {
				t.Fatal(err)
			}
		}, odd},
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
		if err := RunLogins(dir, &out); err != nil || strings.TrimSpace(out.String()) != `[{"agent":"claude","odd":true}]` {
			t.Errorf("%s: %s %v", name, out.String(), err)
		}
	}
	if err := RunLogins(filepath.Join(t.TempDir(), "nada"), &bytes.Buffer{}); err == nil {
		t.Error("sem a pasta, não dá para dizer")
	}
}

func TestLoginQueNaoSeDeixaLerEUmaFalha(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root lê qualquer arquivo")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "claude", ".credentials.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(claudeLogin("")), 0); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := RunLogins(dir, &out); err == nil || out.Len() > 0 {
		t.Errorf("uma falha não é uma troca de conta: %q %v", out.String(), err)
	}
	if err := EraseLogin(dir, "claude", ""); err == nil || errors.Is(err, ErrOtherLogin) {
		t.Errorf("sem ler, não se apaga: %v", err)
	}
}

// A pasta é de todas as sandboxes da pessoa: o arquivo pode ter mudado desde a tela.
func TestApagarSoOLoginDaContaDita(t *testing.T) {
	exists := func(path string) bool { _, err := os.Lstat(path); return err == nil }
	dir := t.TempDir()
	path := filepath.Join(dir, "claude", ".credentials.json")
	write := func(path, content string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	erase := func(account string) error { return EraseLogin(dir, "claude", account) }
	if err := erase(orgA); err != nil {
		t.Errorf("nada a apagar: %v", err)
	}
	write(path, claudeLogin(`,"organizationUuid":"`+orgA+`"`))
	write(filepath.Join(dir, "claude", "outro"), "x")
	for _, other := range []string{"", personA} {
		if err := erase(other); !errors.Is(err, ErrOtherLogin) || !exists(path) {
			t.Errorf("de outra conta: %v", err)
		}
	}
	if err := erase(orgA); err != nil || exists(path) || !exists(filepath.Join(dir, "claude", "outro")) {
		t.Errorf("só o login sai: %v", err)
	}

	// Sai o link, e não o que está do outro lado.
	elsewhere := t.TempDir()
	write(filepath.Join(elsewhere, ".credentials.json"), claudeLogin(""))
	if err := os.Symlink(filepath.Join(elsewhere, ".credentials.json"), path); err != nil {
		t.Fatal(err)
	}
	if err := erase(""); err != nil || exists(path) {
		t.Errorf("link no lugar do arquivo: %v", err)
	}
	if err := errors.Join(os.RemoveAll(filepath.Join(dir, "claude")), os.Symlink(elsewhere, filepath.Join(dir, "claude"))); err != nil {
		t.Fatal(err)
	}
	if err := erase(""); err != nil || exists(filepath.Join(dir, "claude")) || !exists(filepath.Join(elsewhere, ".credentials.json")) {
		t.Errorf("link no lugar da pasta: %v", err)
	}
	if err := EraseLogin(filepath.Join(dir, "nada"), "claude", ""); err == nil {
		t.Error("sem a pasta, não dá para apagar")
	}
	if err := EraseLogin(dir, "opencode", ""); err != nil {
		t.Errorf("quem não divide o login: %v", err)
	}
}
