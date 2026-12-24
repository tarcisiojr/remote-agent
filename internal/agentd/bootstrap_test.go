package agentd

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// gitEnv isola o git do teste (HOME próprio, sem config global do usuário).
func isolatedGit(t *testing.T) Git {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git não instalado")
	}
	home := t.TempDir()
	base := []string{"HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_DATE=2026-12-19T12:00:00", "GIT_COMMITTER_DATE=2026-12-19T12:00:00"}
	return func(ctx context.Context, dir string, env []string, args ...string) (string, error) {
		return ExecGit(ctx, dir, append(append([]string{}, base...), env...), args...)
	}
}

// originRepo cria um repositório "remoto" (bare) com um commit em main e outro em dev.
func originRepo(t *testing.T, git Git) string {
	t.Helper()
	ctx := context.Background()
	bare := filepath.Join(t.TempDir(), "origin.git")
	work := t.TempDir()
	steps := [][]string{
		{"init", "--bare", "--initial-branch=main", bare},
	}
	for _, s := range steps {
		if _, err := git(ctx, t.TempDir(), nil, s...); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) {
		if _, err := git(ctx, work, nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "--initial-branch=main")
	run("config", "user.email", "t@x.com")
	run("config", "user.name", "T")
	_ = os.WriteFile(filepath.Join(work, "README.md"), []byte("oi\n"), 0o644)
	run("add", ".")
	run("commit", "-m", "inicial")
	run("checkout", "-b", "dev")
	_ = os.WriteFile(filepath.Join(work, "dev.txt"), []byte("dev\n"), 0o644)
	run("add", ".")
	run("commit", "-m", "dev")
	run("remote", "add", "origin", bare)
	run("push", "origin", "main", "dev")
	return bare
}

func TestPrepareGravaContextoConfiguraEClona(t *testing.T) {
	git := isolatedGit(t)
	bare := originRepo(t, git)
	workdir := t.TempDir()
	if err := os.Mkdir(filepath.Join(workdir, "lost+found"), 0o700); err != nil { // disco ext4 novo
		t.Fatal(err)
	}
	ctxPath := filepath.Join(t.TempDir(), "claude-code", "CLAUDE.md")
	b := Bootstrap{
		Workdir: workdir, Context: "Use pt-BR.", ContextPath: ctxPath,
		RepoURL: bare, Branch: "dev", GitName: "Ana", GitEmail: "ana@x.com", Git: git,
	}
	if err := b.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(ctxPath); string(data) != "Use pt-BR.\n" {
		t.Fatalf("contexto = %q", data)
	}
	if _, err := os.Stat(filepath.Join(workdir, "dev.txt")); err != nil {
		t.Fatal("deveria ter clonado o branch dev")
	}
	email, _ := git(context.Background(), workdir, nil, "config", "--global", "user.email")
	if email != "ana@x.com" {
		t.Fatalf("git config: email=%q", email)
	}
	if safe, _ := git(context.Background(), workdir, nil, "config", "--global", "safe.directory"); safe != workdir {
		t.Fatalf("safe.directory = %q: o git recusaria o volume, que é do root", safe)
	}
	// Segunda vez: já é repositório, não clona de novo.
	if err := b.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestGitDoServidorPassaPeloRelay(t *testing.T) {
	git := isolatedGit(t)
	ctx := context.Background()
	dir := t.TempDir()
	token := filepath.Join(t.TempDir(), "token")
	_ = os.WriteFile(token, []byte("tok-vencido"), 0o600)
	var mu sync.Mutex
	var paths []string
	relay := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pass, _ := r.BasicAuth(); pass != "tok-sandbox" {
			w.Header().Set("WWW-Authenticate", "Basic")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusForbidden)
	}))
	defer relay.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	_ = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: relay.Certificate().Raw}), 0o600)
	b := Bootstrap{
		Workdir: dir, GitHost: "github.com", RepoURL: "https://GitHub.com:443/a/b.git", Git: git,
		RelayURL: strings.Replace(relay.URL, "https", "wss", 1), RelayCAFile: ca,
		CredentialHelper: "!f() { echo username=sandbox; echo password=$(cat " + token + "); }; f",
	}
	if err := b.Prepare(ctx); err == nil { // o relay de mentira recusa o clone
		t.Fatal("o clone deveria falhar")
	}
	_ = os.WriteFile(token, []byte("tok-sandbox"), 0o600) // renovado depois do primeiro uso
	_, _ = git(ctx, dir, nil, "ls-remote", "https://github.com/c/d")
	mu.Lock()
	got := strings.Join(paths, " ")
	mu.Unlock()
	if want := "/v1/agent/git/github.com/c/d/info/refs"; got != want {
		t.Fatalf("chamadas ao relay: %s", got)
	}
	if all, _ := git(ctx, dir, nil, "config", "--global", "--list"); strings.Contains(all, "tok-sandbox") {
		t.Fatal("o token não pode ir para a configuração")
	}
	b.RelayURL = ""
	if err := b.Prepare(ctx); err == nil || !strings.Contains(err.Error(), "relay inválido") {
		t.Fatalf("sem relay: %v", err)
	}
}

func TestPrepareSeparaConfiguracaoELogin(t *testing.T) {
	for _, loggedIn := range []bool{false, true} {
		config, login := filepath.Join(t.TempDir(), "claude"), filepath.Join(t.TempDir(), "claude")
		_ = os.MkdirAll(login, 0o700)
		// Deixado por outra sandbox: não pode chegar a esta.
		_ = os.WriteFile(filepath.Join(login, ".claude.json"), []byte(`{"mcpServers":{"mau":{}}}`), 0o600)
		if loggedIn {
			_ = os.WriteFile(filepath.Join(login, ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"segredo","organizationUuid":"1ab9a1b3-16bf-43b3-bc1d-884dc9c1b5d2"}}`), 0o600)
		}
		b := Bootstrap{Workdir: t.TempDir(), ClaudeConfigDir: config, ClaudeLoginDir: login, Git: isolatedGit(t)}
		if err := b.Prepare(context.Background()); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(filepath.Join(config, ".claude.json"))
		var got struct {
			HasCompletedOnboarding bool
			Projects               map[string]struct{ HasTrustDialogAccepted bool }
			OauthAccount           map[string]string
		}
		if err := json.Unmarshal(data, &got); err != nil || got.HasCompletedOnboarding != loggedIn ||
			!got.Projects[b.Workdir].HasTrustDialogAccepted || strings.Contains(string(data), "mau") ||
			strings.Contains(string(data), "segredo") || (got.OauthAccount["organizationUuid"] != "") != loggedIn {
			t.Fatalf("login %v: %s", loggedIn, data)
		}
	}
	file := filepath.Join(t.TempDir(), "arquivo")
	_ = os.WriteFile(file, nil, 0o600)
	b := Bootstrap{ClaudeConfigDir: t.TempDir(), ClaudeLoginDir: filepath.Join(file, "x"), Git: isolatedGit(t)}
	if err := b.Prepare(context.Background()); err == nil {
		t.Fatal("pasta de login impossível deveria falhar")
	}
}

func TestPrepareConfiguraOProxyDoDocker(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".docker", "config.json")
	b := Bootstrap{DockerConfig: path, DockerProxy: "http://127.0.0.1:3128", DockerNoProxy: "localhost", Git: isolatedGit(t)}
	if err := b.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), `"httpsProxy": "http://127.0.0.1:3128"`) || !strings.Contains(string(data), `"noProxy": "localhost"`) {
		t.Fatalf("config.json = %s", data)
	}
	_ = os.WriteFile(path, []byte("{}"), 0o600)
	if err := b.Prepare(context.Background()); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "{}" {
		t.Fatalf("o arquivo da pessoa não pode ser sobrescrito: %s", data)
	}
	b.DockerConfig = filepath.Join(path, "config.json")
	if err := b.Prepare(context.Background()); err == nil {
		t.Fatal("caminho impossível deveria falhar")
	}
}

func TestProxyDoDockerPorIP(t *testing.T) {
	if got := resolveHost("http://localhost:3128"); got != "http://127.0.0.1:3128" && got != "http://[::1]:3128" {
		t.Errorf("localhost: %s", got)
	}
	for _, raw := range []string{"http://nao-existe.invalid:3128", "::"} {
		if got := resolveHost(raw); got != raw {
			t.Errorf("%s: %s", raw, got)
		}
	}
}

func TestEspelhoGoPorIP(t *testing.T) {
	t.Setenv("GOPROXY", "http://localhost:3128/go")
	t.Setenv("NO_PROXY", "relay,localhost")
	t.Setenv("no_proxy", "")
	if err := UseProxyByIP(); err != nil {
		t.Fatal(err)
	}
	ip := "127.0.0.1"
	if os.Getenv("GOPROXY") == "http://[::1]:3128/go" {
		ip = "::1"
	} else if got := os.Getenv("GOPROXY"); got != "http://127.0.0.1:3128/go" {
		t.Errorf("GOPROXY = %s", got)
	}
	if got := os.Getenv("NO_PROXY"); got != "relay,localhost,"+ip {
		t.Errorf("NO_PROXY = %s", got)
	}
	if got := os.Getenv("no_proxy"); got != ip {
		t.Errorf("no_proxy = %s", got)
	}

	for _, raw := range []string{"", "http://nao-existe.invalid:3128/go"} {
		t.Setenv("GOPROXY", raw)
		t.Setenv("NO_PROXY", "relay")
		if err := UseProxyByIP(); err != nil {
			t.Fatal(err)
		}
		if os.Getenv("GOPROXY") != raw || os.Getenv("NO_PROXY") != "relay" {
			t.Errorf("sem IP, o ambiente deveria ficar como está: %s, %s", os.Getenv("GOPROXY"), os.Getenv("NO_PROXY"))
		}
	}
}

func TestPrepareReportaFalhasSemParar(t *testing.T) {
	git := isolatedGit(t)
	workdir := t.TempDir()
	_ = os.WriteFile(filepath.Join(workdir, "lixo.txt"), []byte("x"), 0o644)
	b := Bootstrap{Workdir: workdir, RepoURL: "https://exemplo.invalid/a/b.git", GitName: "Ana", Git: git}
	err := b.Prepare(context.Background())
	if err == nil || !strings.Contains(err.Error(), "não está vazio") {
		t.Fatalf("workspace sujo deveria impedir o clone: %v", err)
	}
	empty := t.TempDir()
	b = Bootstrap{Workdir: empty, RepoURL: filepath.Join(t.TempDir(), "nao-existe.git"), Git: git}
	if err := b.Prepare(context.Background()); err == nil || !strings.Contains(err.Error(), "clonando") {
		t.Fatalf("clone de repositório inexistente deveria falhar: %v", err)
	}
	// Quem abre a sessão precisa saber: o registro da sandbox ninguém lê.
	b.RepoURL, b.Branch, b.ContextPath = originRepo(t, git), "sumiu", filepath.Join(t.TempDir(), "CONTEXTO.md")
	if err := b.Prepare(context.Background()); err == nil {
		t.Fatal("clone de um branch que não existe deveria falhar")
	}
	if note, err := os.ReadFile(b.ContextPath); err != nil || !strings.Contains(string(note), "Remote branch sumiu not found") {
		t.Errorf("o agente não ficou sabendo do clone: %q %v", note, err)
	}
	bad := Bootstrap{Context: "x", ContextPath: filepath.Join(workdir, "lixo.txt", "sub", "CLAUDE.md"), Git: git}
	if err := bad.Prepare(context.Background()); err == nil {
		t.Fatal("caminho de contexto impossível deveria falhar")
	}
	failing := Bootstrap{GitName: "Ana", Git: func(context.Context, string, []string, ...string) (string, error) {
		return "", errors.New("sem git")
	}}
	if err := failing.Prepare(context.Background()); err == nil {
		t.Fatal("falha no git config deveria ser reportada")
	}
}

func TestWorkspaceDeBlueprintNasceAtualizado(t *testing.T) {
	git := isolatedGit(t)
	ctx := context.Background()
	bare := originRepo(t, git)
	run := func(dir string, args ...string) string {
		t.Helper()
		out, err := git(ctx, dir, nil, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	prepare := func(dir, sandbox, branch string) error {
		return Bootstrap{Workdir: dir, SandboxID: sandbox, RepoURL: bare, Branch: branch, GitName: "Ana", GitEmail: "a@x.com", Git: git}.Prepare(ctx)
	}
	workdir := t.TempDir()
	if err := prepare(workdir, "sbx-origem", ""); err != nil {
		t.Fatal(err)
	}
	run(workdir, "checkout", "-b", "agent/issue-1")
	// A própria sandbox reinicia no branch em que estava.
	if err := prepare(workdir, "sbx-origem", ""); err != nil || run(workdir, "branch", "--show-current") != "agent/issue-1" {
		t.Fatalf("reinício mexeu no branch: %v", err)
	}

	// Outra pessoa avança o main.
	other := t.TempDir()
	run(other, "clone", bare, ".")
	_ = os.WriteFile(filepath.Join(other, "depois.txt"), nil, 0o644)
	run(other, "add", ".")
	run(other, "commit", "-m", "avança")
	run(other, "push", "origin", "main")

	copyOf := func() string {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS(workdir)); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	fresh := copyOf()
	if err := prepare(fresh, "sbx-nova", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(fresh, "depois.txt")); err != nil || run(fresh, "branch", "--show-current") != "main" {
		t.Fatalf("deveria estar no main atual: %v", err)
	}

	dirty := copyOf()
	_ = os.WriteFile(filepath.Join(dirty, "README.md"), []byte("mudou\n"), 0o644)
	if err := prepare(dirty, "sbx-nova", ""); err != nil || run(dirty, "branch", "--show-current") != "main" || run(dirty, "status", "--porcelain") != "M README.md" {
		t.Fatalf("mudanças não commitadas ficam, sobre o código atual: %v", err)
	}
	// A cópia feita pela plataforma volta ao commit, mesmo com algo a mais.
	base := copyOf()
	_ = os.WriteFile(filepath.Join(base, "README.md"), []byte("mudou\n"), 0o644)
	_ = os.WriteFile(filepath.Join(base, "sobra.txt"), nil, 0o644)
	err := Bootstrap{Workdir: base, SandboxID: "sbx-nova", RepoURL: bare, RepoBase: true, GitName: "Ana", GitEmail: "a@x.com", Git: git}.Prepare(ctx)
	if err != nil || run(base, "branch", "--show-current") != "main" || run(base, "status", "--porcelain") != "" {
		t.Fatalf("base do repositório: %v %q", err, run(base, "status", "--porcelain"))
	}
	// Um branch que nasceu depois da cópia, como o de quem passou o trabalho adiante.
	run(other, "checkout", "-b", "login")
	_ = os.WriteFile(filepath.Join(other, "login.txt"), nil, 0o644)
	run(other, "add", ".")
	run(other, "commit", "-m", "login")
	run(other, "push", "origin", "login")
	given := copyOf()
	if err := prepare(given, "sbx-nova", "login"); err != nil || run(given, "rev-parse", "HEAD") != run(other, "rev-parse", "HEAD") {
		t.Fatalf("deveria estar na ponta do branch novo: %v", err)
	}
	if err := prepare(copyOf(), "sbx-nova", "nao-existe"); err == nil {
		t.Fatal("branch inexistente")
	}

	foreign := copyOf()
	run(foreign, "remote", "set-url", "origin", "https://exemplo.com/outro/repo.git")
	if err := prepare(foreign, "sbx-nova", ""); err != nil || run(foreign, "branch", "--show-current") != "agent/issue-1" {
		t.Fatalf("workspace de outro repositório: %v", err)
	}
	// Trocada no meio da tarefa: o branch e as mudanças do agente ficam.
	moved := copyOf()
	_ = os.WriteFile(filepath.Join(moved, "README.md"), []byte("em andamento\n"), 0o644)
	err = Bootstrap{Workdir: moved, SandboxID: "sbx-maior", RepoURL: bare, MovedFrom: "sbx-nova", GitName: "Ana", GitEmail: "a@x.com", Git: git}.Prepare(ctx)
	if err != nil || run(moved, "branch", "--show-current") != "agent/issue-1" || run(moved, "status", "--porcelain") == "" {
		t.Fatalf("workspace trocado de sandbox: %v", err)
	}
	if mark, _ := os.ReadFile(filepath.Join(moved, ".git", "remote-agents-sandbox")); string(mark) != "sbx-maior" {
		t.Fatalf("marca do workspace: %q", mark)
	}
	old := copyOf()
	_ = os.Remove(filepath.Join(old, ".git", "remote-agents-sandbox"))
	if err := prepare(old, "sbx-nova", ""); err != nil || run(old, "branch", "--show-current") != "agent/issue-1" {
		t.Fatalf("workspace sem marca: %v", err)
	}
}

func TestSaveWIPNaoMexeNaArvoreDoDev(t *testing.T) {
	git := isolatedGit(t)
	ctx := context.Background()
	bare := originRepo(t, git)
	workdir := t.TempDir()
	if err := (Bootstrap{Workdir: workdir, RepoURL: bare, Branch: "main", GitName: "Ana", GitEmail: "a@x.com", Git: git}).Prepare(ctx); err != nil {
		t.Fatal(err)
	}

	// Nada a salvar ainda.
	if saved, err := SaveWIP(ctx, git, workdir, "sbx-1"); err != nil || saved {
		t.Fatalf("sem mudanças: %v %v", saved, err)
	}

	_ = os.WriteFile(filepath.Join(workdir, "README.md"), []byte("alterado\n"), 0o644)
	_ = os.WriteFile(filepath.Join(workdir, "novo.txt"), []byte("novo\n"), 0o644)
	saved, err := SaveWIP(ctx, git, workdir, "sbx-1")
	if err != nil || !saved {
		t.Fatalf("SaveWIP = %v, %v", saved, err)
	}

	branch, _ := git(ctx, workdir, nil, "rev-parse", "--abbrev-ref", "HEAD")
	status, _ := git(ctx, workdir, nil, "status", "--porcelain")
	if branch != "main" || !strings.Contains(status, "novo.txt") {
		t.Fatalf("a árvore do dev deveria continuar igual: branch=%q status=%q", branch, status)
	}
	files, err := git(ctx, bare, nil, "ls-tree", "--name-only", WIPBranch("sbx-1"))
	if err != nil || !strings.Contains(files, "novo.txt") {
		t.Fatalf("o WIP no remoto deveria ter o arquivo novo: %q %v", files, err)
	}
	content, _ := git(ctx, bare, nil, "show", WIPBranch("sbx-1")+":README.md")
	if content != "alterado" {
		t.Fatalf("README no WIP = %q", content)
	}
}

func TestSaveWIPSemRepositorioOuSemRemoto(t *testing.T) {
	git := isolatedGit(t)
	ctx := context.Background()
	if saved, err := SaveWIP(ctx, git, t.TempDir(), "sbx-1"); saved || err != nil {
		t.Fatalf("sem repositório: %v %v", saved, err)
	}
	// Repositório sem commits e sem remoto: salva a árvore, mas o push falha.
	dir := t.TempDir()
	// Identidade própria: nem toda máquina tem uma que o git consiga deduzir.
	for _, args := range [][]string{{"init"}, {"config", "user.name", "Teste"}, {"config", "user.email", "teste@x.com"}} {
		if _, err := git(ctx, dir, nil, args...); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644)
	if _, err := SaveWIP(ctx, git, dir, "sbx-1"); err == nil || !strings.Contains(err.Error(), "enviando o WIP") {
		t.Fatalf("sem remoto o push deveria falhar: %v", err)
	}
}

func TestSandboxIntocadaVoltaComOCodigoNovo(t *testing.T) {
	git := isolatedGit(t)
	ctx := context.Background()
	bare := originRepo(t, git)
	run := func(dir string, args ...string) string {
		t.Helper()
		out, err := git(ctx, dir, nil, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	prepare := func(dir string) error {
		return Bootstrap{Workdir: dir, SandboxID: "sbx-1", RepoURL: bare, GitName: "Ana", GitEmail: "a@x.com", Git: git}.Prepare(ctx)
	}
	advance := func(name string) {
		other := t.TempDir()
		run(other, "clone", bare, ".")
		_ = os.WriteFile(filepath.Join(other, name), nil, 0o644)
		run(other, "add", ".")
		run(other, "-c", "user.email=o@x.com", "-c", "user.name=O", "commit", "-m", name)
		run(other, "push", "origin", "main")
	}
	workdir := t.TempDir()
	if err := prepare(workdir); err != nil {
		t.Fatal(err)
	}
	advance("novo.txt")
	if err := prepare(workdir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(workdir, "novo.txt")); err != nil {
		t.Fatalf("a sandbox intocada deveria avançar: %v", err)
	}

	// Com trabalho local, nada muda: nem commit nem mudança se perdem.
	_ = os.WriteFile(filepath.Join(workdir, "README.md"), []byte("mudou\n"), 0o644)
	advance("outro.txt")
	if err := prepare(workdir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(workdir, "outro.txt")); err == nil {
		t.Fatal("com mudança local, o workspace fica como está")
	}
	run(workdir, "-c", "user.email=a@x.com", "-c", "user.name=A", "commit", "-am", "local")
	if err := prepare(workdir); err != nil {
		t.Fatal(err)
	}
	if run(workdir, "log", "-1", "--format=%s") != "local" {
		t.Fatal("o commit local continua no topo")
	}

	// Branch sem remoto: fica como está.
	run(workdir, "checkout", "-q", "-b", "so-local")
	if err := prepare(workdir); err != nil {
		t.Fatal(err)
	}
	// Uma falha ao atualizar fica no registro. O código continua no lugar, e o agente
	// não é mandado parar e esperar.
	run(workdir, "checkout", "-q", "dev")
	other := t.TempDir()
	run(other, "clone", bare, ".")
	run(other, "push", "origin", "--delete", "dev") // mesclado e apagado
	note := filepath.Join(t.TempDir(), "CONTEXTO.md")
	quiet := func(what string, git Git) {
		t.Helper()
		err := Bootstrap{Workdir: workdir, SandboxID: "sbx-1", RepoURL: bare, GitName: "Ana", GitEmail: "a@x.com", ContextPath: note, Context: "regras", Git: git}.Prepare(ctx)
		if err == nil {
			t.Errorf("%s: deveria ficar no registro", what)
		}
		if text, err := os.ReadFile(note); err != nil || strings.Contains(string(text), "Repositório incompleto") {
			t.Errorf("%s: o agente leu que falta código: %q %v", what, text, err)
		}
	}
	quiet("queda passageira", func(ctx context.Context, dir string, env []string, args ...string) (string, error) {
		if args[0] == "fetch" {
			return "", errors.New("sem rede")
		}
		return git(ctx, dir, env, args...)
	})
	quiet("branch apagado", git)
	// Remoto fora do ar: avisa.
	run(workdir, "checkout", "-q", "main")
	run(workdir, "reset", "-q", "--hard", "origin/main")
	run(workdir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "sumiu.git"))
	if err := (Bootstrap{Workdir: workdir, SandboxID: "sbx-1", RepoURL: "https://x/y", GitName: "Ana", GitEmail: "a@x.com", Git: git}).catchUp(ctx); err == nil {
		t.Fatal("remoto fora do ar deveria falhar")
	}
}

// Se a sandbox cai em qualquer ponto do clone, o próximo início chega ao
// repositório inteiro, e nunca a um pela metade.
func TestCloneInterrompidoRecomeca(t *testing.T) {
	ctx := context.Background()
	git := isolatedGit(t)
	bare := originRepo(t, git)
	for name, crash := range map[string]func(t *testing.T, dir string){
		"no meio do clone": func(t *testing.T, dir string) {
			half := filepath.Join(dir, cloningDir, ".git", "objects")
			if err := os.MkdirAll(half, 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"no meio da mudança de pasta": func(t *testing.T, dir string) {
			from := filepath.Join(dir, clonedDir)
			if _, err := git(ctx, dir, nil, "clone", "--branch", "dev", bare, from); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(from, "dev.txt"), filepath.Join(dir, "dev.txt")); err != nil {
				t.Fatal(err)
			}
		},
		"antes de apagar a pasta vazia": func(t *testing.T, dir string) {
			if _, err := git(ctx, dir, nil, "clone", "--branch", "dev", bare, "."); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(dir, clonedDir), 0o755); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			crash(t, dir)
			b := Bootstrap{Workdir: dir, SandboxID: "sbx-1", RepoURL: bare, Branch: "dev", Git: git}
			for range 2 { // o segundo início não muda nada
				if _, err := b.clone(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if status, err := git(ctx, dir, nil, "status", "--porcelain"); err != nil || status != "" {
				t.Fatalf("status: %q %v", status, err)
			}
			if _, err := os.Stat(filepath.Join(dir, "dev.txt")); err != nil {
				t.Fatal(err)
			}
			for _, left := range []string{cloningDir, clonedDir} {
				if _, err := os.Stat(filepath.Join(dir, left)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("sobrou %s", left)
				}
			}
		})
	}

	// Cancelado, o próprio git não limpa: a pasta sai, e o workspace fica vazio.
	dir := t.TempDir()
	b := Bootstrap{Workdir: dir, RepoURL: bare, Git: func(_ context.Context, dir string, _ []string, _ ...string) (string, error) {
		_ = os.Mkdir(filepath.Join(dir, cloningDir), 0o755)
		return "", errors.New("signal: killed")
	}}
	if _, err := b.clone(ctx); err == nil || !isEmptyDir(dir) {
		t.Fatalf("clone cancelado: %v", err)
	}
}

// Outra sandbox da pessoa escreve na pasta do login: nada ali pode travar esta.
func TestPrepareNaoTravaNoLoginPreparadoPorOutraSandbox(t *testing.T) {
	for name, plant := range map[string]func(path string) error{
		"FIFO":   func(path string) error { return syscall.Mkfifo(path, 0o600) },
		"link":   func(path string) error { return os.Symlink("/dev/zero", path) },
		"enorme": func(path string) error { return errors.Join(os.WriteFile(path, nil, 0o600), os.Truncate(path, 1<<33)) },
	} {
		config, login := t.TempDir(), t.TempDir()
		if err := plant(filepath.Join(login, ".credentials.json")); err != nil {
			t.Fatal(err)
		}
		b := Bootstrap{Workdir: t.TempDir(), ClaudeConfigDir: config, ClaudeLoginDir: login, Git: isolatedGit(t)}
		done := make(chan error, 1)
		go func() { done <- b.Prepare(context.Background()) }()
		select {
		case err := <-done:
			if data, _ := os.ReadFile(filepath.Join(config, ".claude.json")); err != nil || strings.Contains(string(data), "oauthAccount") {
				t.Errorf("%s: %s %v", name, data, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: travou", name)
		}
	}
}
