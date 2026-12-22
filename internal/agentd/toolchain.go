package agentd

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"remote-agents/internal/adapter"
	"remote-agents/internal/protocol"
)

// idiomaticTools são as linguagens cuja versão o mise lê dos arquivos do
// próprio projeto (go.mod, .nvmrc, .python-version…).
const idiomaticTools = "go,node,python,ruby,java,rust,deno,bun,terraform,flutter"

// ToolsDir é onde ficam as ferramentas e os caches que o agente instala. Fica
// no volume do workspace para sobreviver à suspensão e ir junto no blueprint; e
// dentro de .git porque linters, testes e o próprio git não olham ali.
func ToolsDir(workdir string) string {
	if isRepo(workdir) {
		return filepath.Join(workdir, ".git", "remote-agents", "tools")
	}
	return filepath.Join(workdir, ".remote-agents", "tools")
}

// toolchainEnv aponta os instaladores de cada linguagem para dir.
func toolchainEnv(dir, workdir string) map[string]string {
	at := func(parts ...string) string { return filepath.Join(append([]string{dir}, parts...)...) }
	return map[string]string{
		"MISE_DATA_DIR":                            at("mise"),
		"MISE_GLOBAL_CONFIG_FILE":                  at("mise", "config.toml"),
		"MISE_TRUSTED_CONFIG_PATHS":                workdir,
		"MISE_YES":                                 "1",
		"MISE_IDIOMATIC_VERSION_FILE_ENABLE_TOOLS": idiomaticTools,
		"XDG_CACHE_HOME":                           at("cache"),
		"GOPATH":                                   at("go"),
		"CARGO_HOME":                               at("cargo"),
		"RUSTUP_HOME":                              at("rustup"),
		"GRADLE_USER_HOME":                         at("gradle"),
		"MAVEN_ARGS":                               "-Dmaven.repo.local=" + at("maven"),
		"NUGET_PACKAGES":                           at("nuget"),
		"UV_PYTHON_INSTALL_DIR":                    at("uv", "python"),
		"npm_config_cache":                         at("cache", "npm"),
		"npm_config_store_dir":                     at("pnpm-store"),
	}
}

// UseToolchain prepara o ambiente para instalar o que o projeto pedir, sem root
// e sem refazer em cada sandbox. O que a pessoa já definiu prevalece.
func UseToolchain(workdir string) error {
	dir := ToolsDir(workdir)
	for _, sub := range []string{"mise", "cache"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return fmt.Errorf("criando a pasta das ferramentas: %w", err)
		}
	}
	for name, value := range toolchainEnv(dir, workdir) {
		if os.Getenv(name) != "" {
			continue
		}
		if err := os.Setenv(name, value); err != nil {
			return err
		}
	}
	bins := []string{filepath.Join(dir, "mise", "shims"), filepath.Join(dir, "go", "bin"), filepath.Join(dir, "cargo", "bin")}
	path := append(append(bins, os.Getenv("PATH")), agentBins(agentsDir)...)
	return os.Setenv("PATH", strings.Join(path, string(os.PathListSeparator)))
}

// agentsDir é onde a plataforma monta os agentes cadastrados.
var agentsDir = protocol.AgentsDir

// agentBins são as pastas bin/ dos agentes montados. Vêm no fim do PATH: as
// ferramentas do projeto (o Node dele, por exemplo) têm precedência.
func agentBins(root string) []string {
	dirs, _ := filepath.Glob(filepath.Join(root, "*", "bin")) // o padrão é fixo e válido
	bins := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if info, err := os.Stat(d); err == nil && info.IsDir() {
			bins = append(bins, d)
		}
	}
	// Os da plataforma vêm antes: um cadastrado com o mesmo executável não toma o
	// lugar deles para quem não diz o agente.
	slices.SortStableFunc(bins, func(a, b string) int { return platformRank(a) - platformRank(b) })
	return bins
}

func platformRank(bin string) int {
	if _, ok := adapter.ByID(filepath.Base(filepath.Dir(bin))); ok {
		return 0
	}
	return 1
}
