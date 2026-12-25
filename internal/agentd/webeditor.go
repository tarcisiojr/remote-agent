package agentd

import (
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// webEditorGrace é quanto o editor tem para gravar e sair.
const webEditorGrace = 4 * time.Second

// webEditorReconnect é quanto o editor guarda o que rodava para uma aba que sumiu. Outra aba
// sobe tudo de novo ao lado, e os dois juntos não cabem na memória.
const webEditorReconnect = time.Minute

// WebEditor roda o editor no navegador, num ambiente que não é o da sandbox: tem o workspace
// dela e nada mais. Tudo o que ele grava fora do workspace vai para Home, que acaba com o
// ambiente.
type WebEditor struct {
	// Dir é onde a imagem do editor está montada.
	Dir     string
	Workdir string
	Home    string
	Port    int
	// GitName e GitEmail são de quem abriu o editor: os commits saem em nome da pessoa.
	GitName, GitEmail string
	Log               *slog.Logger
}

// Prepare cria a configuração do editor e do git. O ambiente do processo já precisa ser o
// das ferramentas (UseToolchain).
func (e WebEditor) Prepare(ctx context.Context) error {
	user := filepath.Join(e.Home, "editor", "User")
	if err := os.MkdirAll(user, 0o700); err != nil {
		return err
	}
	settings, err := e.settings()
	if err != nil {
		return err
	}
	keys, err := os.ReadFile(filepath.Join(e.Dir, "keybindings.json"))
	if err != nil {
		return err
	}
	// O repositório local do Maven é o da sandbox: o que ela baixou serve aqui.
	var local struct {
		XMLName xml.Name `xml:"settings"`
		Path    string   `xml:"localRepository"`
	}
	local.Path = filepath.Join(ToolsDir(e.Workdir), "maven")
	maven, _ := xml.Marshal(local) // só texto: não falha
	for path, data := range map[string][]byte{
		filepath.Join(user, "settings.json"):    settings,
		filepath.Join(user, "keybindings.json"): keys,
		e.mavenSettings():                       maven,
	} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return err
		}
	}
	config := [][2]string{{"safe.directory", e.Workdir}}
	if e.GitName != "" {
		config = append(config, [2]string{"user.name", e.GitName})
	}
	if e.GitEmail != "" {
		config = append(config, [2]string{"user.email", e.GitEmail})
	}
	for _, c := range config {
		cmd := exec.CommandContext(ctx, "git", "config", "--global", c[0], c[1])
		cmd.Env = e.env()
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("configurando o git: %w: %s", err, out)
		}
	}
	return nil
}

func (e WebEditor) mavenSettings() string { return filepath.Join(e.Home, "maven.xml") }

// settings são as da imagem com o que só se sabe aqui.
func (e WebEditor) settings() ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(e.Dir, "settings.json"))
	if err != nil {
		return nil, err
	}
	settings := map[string]any{}
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, fmt.Errorf("lendo a configuração do editor: %w", err)
	}
	settings["java.configuration.maven.userSettings"] = e.mavenSettings()
	return json.MarshalIndent(settings, "", "  ")
}

// env é o ambiente do editor, sem o que é do agentd: o código do projeto também o lê.
func (e WebEditor) env() []string {
	env := slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.HasPrefix(v, "AGENTD_") })
	own := map[string]string{
		"HOME": e.Home,
		// Sem endereço, a loja de extensões fica desligada.
		"EXTENSIONS_GALLERY": "{}",
		// Não há terminal para o git perguntar a senha, nem senha a dar.
		"GIT_TERMINAL_PROMPT": "0",
	}
	for _, name := range slices.Sorted(maps.Keys(own)) {
		env = append(env, name+"="+own[name])
	}
	return env
}

func (e WebEditor) command(ctx context.Context) *exec.Cmd {
	cmd := exec.CommandContext(ctx, filepath.Join(e.Dir, "server", "bin", "code-server"),
		"--auth", "none", // quem confere a pessoa é a plataforma, e só ela alcança esta porta
		"--bind-addr", net.JoinHostPort("127.0.0.1", strconv.Itoa(e.Port)),
		"--user-data-dir", filepath.Join(e.Home, "editor"),
		"--extensions-dir", filepath.Join(e.Dir, "no-extensions"),
		"--disable-telemetry", "--disable-update-check", "--disable-workspace-trust", "--disable-proxy",
		"--reconnection-grace-time", strconv.Itoa(int(webEditorReconnect.Seconds())),
		e.Workdir)
	cmd.Dir, cmd.Env = e.Workdir, e.env()
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	// O grupo inteiro recebe o sinal: os servidores de linguagem não ficam para trás.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = webEditorGrace
	return cmd
}

// Run mantém o editor até ctx acabar. O que sai sozinho não volta: o ambiente acaba junto, e
// a plataforma diz à pessoa.
func (e WebEditor) Run(ctx context.Context) error {
	err := e.command(ctx).Run()
	if ctx.Err() != nil {
		return nil
	}
	return fmt.Errorf("o editor parou: %w", cmp.Or(err, errors.New("saiu sem dizer o motivo")))
}

// ServeWebEditor prepara e roda o editor e o liga ao Relay, até ctx acabar ou o editor parar.
func ServeWebEditor(ctx context.Context, e WebEditor, cfg Config) error {
	cfg.OnlyPort = e.Port
	agent, err := New(cfg, nil, nil, e.Log)
	if err != nil {
		return err
	}
	if err := UseToolchain(e.Workdir); err != nil {
		e.Log.Warn("as ferramentas do projeto podem faltar no editor", "erro", err)
	}
	if err := e.Prepare(ctx); err != nil {
		return fmt.Errorf("preparando o editor: %w", err)
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	ended := make(chan error, 1)
	go func() { ended <- e.Run(ctx); stop() }()
	_ = agent.Run(ctx) // só volta com ctx
	return <-ended
}
