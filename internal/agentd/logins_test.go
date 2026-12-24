package agentd

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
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

// Uma sandbox pode tirar a permissão do login, e onde a plataforma não roda como root isso não
// pode deixar a pessoa sem saída: ela é perguntada, e o apagar funciona.
func TestLoginSemPermissaoSoSeApaga(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root lê e apaga qualquer arquivo")
	}
	for name, prepare := range map[string]func(folder, file string) error{
		"arquivo sem leitura": func(_, file string) error { return os.WriteFile(file, []byte(claudeLogin("")), 0) },
		"pasta fechada": func(folder, file string) error {
			return errors.Join(os.WriteFile(file, []byte(claudeLogin("")), 0o600), os.Chmod(folder, 0))
		},
		"pastas fechadas no lugar do arquivo": func(_, file string) error {
			inner := filepath.Join(file, "a", "b")
			return errors.Join(os.MkdirAll(inner, 0o700), os.WriteFile(filepath.Join(inner, "x"), nil, 0),
				os.Chmod(inner, 0), os.Chmod(filepath.Dir(inner), 0), os.Chmod(file, 0))
		},
		"arquivo sem leitura em pasta sem escrita": func(folder, file string) error {
			return errors.Join(os.WriteFile(file, nil, 0), os.Chmod(folder, 0o500))
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			folder := filepath.Join(dir, "claude")
			file := filepath.Join(folder, ".credentials.json")
			t.Cleanup(func() { _ = exec.Command("chmod", "-R", "u+rwX", dir).Run() })
			if err := errors.Join(os.Mkdir(folder, 0o700), prepare(folder, file)); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := RunLogins(dir, &out); err != nil || strings.TrimSpace(out.String()) != `[{"agent":"claude","odd":true}]` {
				t.Fatalf("leitura: %q %v", out.String(), err)
			}
			if err := EraseLogin(dir, "claude", orgA); !errors.Is(err, ErrOtherLogin) {
				t.Errorf("a pessoa viu outra conta: %v", err)
			}
			if err := EraseLogin(dir, "claude", ""); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("o login ficou: %v", err)
			}
		})
	}
}

// Devolver a permissão não alcança o outro lado de um link.
func TestApagarNaoMudaPermissaoPorUmLink(t *testing.T) {
	dir, elsewhere := t.TempDir(), filepath.Join(t.TempDir(), "fora")
	place := filepath.Join(dir, "claude", ".credentials.json")
	if err := errors.Join(os.Mkdir(elsewhere, 0o500), os.MkdirAll(place, 0o700), os.Symlink(elsewhere, filepath.Join(place, "link"))); err != nil {
		t.Fatal(err)
	}
	if err := EraseLogin(dir, "claude", ""); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(elsewhere); err != nil || info.Mode().Perm() != 0o500 {
		t.Errorf("a pasta de fora mudou: %v %v", info, err)
	}
}

// As outras falhas não viram uma pergunta: um disco com defeito não é uma troca de conta.
func TestFalhaDeLeituraDoLoginEUmErro(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = root.Close()
	a, _ := adapter.ByID("claude")
	if login, _, err := savedLogin(root, a); err == nil || login != nil {
		t.Errorf("%+v %v", login, err)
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
