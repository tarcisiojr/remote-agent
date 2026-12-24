package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"remote-agents/internal/claudecode"
	"remote-agents/internal/protocol"
	"remote-agents/internal/shell"
)

// DefaultContextPath é onde o Claude Code lê a memória gerenciada (instruções
// da empresa) no Linux: carregada antes das instruções do usuário e do projeto.
const DefaultContextPath = "/etc/claude-code/CLAUDE.md"

// Git executa comandos git num diretório, com variáveis extras.
type Git func(ctx context.Context, dir string, env []string, args ...string) (string, error)

// ExecGit executa o git real, sem prompts interativos (falha em vez de travar).
func ExecGit(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "GIT_TERMINAL_PROMPT=0"), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// Bootstrap prepara a sandbox antes de aceitar sessões.
type Bootstrap struct {
	Workdir     string
	Context     string // instruções da empresa e do blueprint
	ContextPath string
	// File é o arquivo de instruções, se outra parte do agentd também escreve
	// nele; nil usa Context e ContextPath.
	File *ContextFile
	// SandboxID distingue o workspace próprio do que veio copiado de outra.
	SandboxID string
	RepoURL   string
	// RepoBase indica que o workspace é uma cópia feita pela plataforma logo
	// depois do clone: nada do que veio a mais nela precisa ser mantido.
	RepoBase bool
	// MovedFrom é a sandbox anterior da mesma tarefa, quando a plataforma trocou
	// de sandbox no meio do trabalho: o workspace fica como o agente deixou.
	MovedFrom string
	Branch    string
	GitName   string
	GitEmail  string
	// GitHost é o servidor cujo git passa pela plataforma, que tem a credencial.
	// Vazio, o git vai direto. RelayCAFile é a CA do Relay, se não for pública.
	GitHost     string
	RelayURL    string
	RelayCAFile string
	// CredentialHelper é o comando que dá ao git o token de agora.
	CredentialHelper string
	Git              Git
	// ClaudeConfigDir e ClaudeLoginDir são a pasta de configuração da sandbox e
	// a do login do usuário, compartilhada. Vazias, nada é preparado.
	ClaudeConfigDir string
	ClaudeLoginDir  string
	// DockerConfig é o config.json do cliente Docker; vazio se a sandbox não
	// tem Docker. DockerProxy e DockerNoProxy valem nos builds e containers.
	DockerConfig  string
	DockerProxy   string
	DockerNoProxy string
	// Resources é o que a sandbox recebeu; nil desliga o aviso sobre o
	// devcontainer.json do repositório.
	Resources *Resources
	// Toolchain prepara o ambiente das ferramentas, depois do clone e antes do Setup.
	Toolchain func(workdir string) error
	// Setup é o script de preparação do blueprint; a saída vai para SetupLog.
	Setup        string
	SetupLog     string
	SetupTimeout time.Duration
	// Trial é a sandbox de teste: o workspace salvo que não dá para atualizar é um
	// erro, e não algo que se mantém calado.
	Trial bool
	// Saved, numa sandbox de teste, pede que o workspace salvo seja levado ao código de
	// agora e recebe o resultado.
	Saved *SavedUpdate
}

// Prepare grava o contexto, configura o git, clona o repositório e roda a
// preparação do blueprint.
// Cada etapa é independente: uma falha é devolvida, mas não impede as demais.
func (b Bootstrap) Prepare(ctx context.Context) error {
	if b.Git == nil {
		b.Git = ExecGit
	}
	if b.File == nil {
		b.File = &ContextFile{Path: b.ContextPath, Text: b.Context}
	}
	var errs []error
	if err := b.File.Write(); err != nil {
		errs = append(errs, err)
	}
	if err := b.configureGit(ctx); err != nil {
		errs = append(errs, err)
	}
	if err := b.configureClaude(); err != nil {
		errs = append(errs, err)
	}
	if err := b.configureDocker(); err != nil {
		errs = append(errs, err)
	}
	existing, err := b.clone(ctx)
	if err != nil {
		errs = append(errs, err)
		if err := b.File.Add(cloneFailureNote(err)); err != nil {
			errs = append(errs, err)
		}
	} else if existing && b.Saved == nil { // a atualização já deixou o workspace salvo na ponta
		// Sem a nota: o código que o agente já tinha continua no lugar.
		if err := b.catchUp(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if note, err := b.repoNeedsNote(); err != nil {
		errs = append(errs, err)
	} else if note != "" {
		if err := b.File.Add(note); err != nil {
			errs = append(errs, err)
		}
	}
	if b.Toolchain != nil {
		if err := b.Toolchain(b.Workdir); err != nil {
			errs = append(errs, err)
		}
	}
	if err := b.runSetup(ctx); err != nil {
		errs = append(errs, err)
		if err := b.File.Add(b.setupFailureNote(err)); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// configureClaude evita que cada sandbox nova repita as telas de boas-vindas de
// quem já entrou. Sem login, elas aparecem e levam até ele. O workspace entra
// como confiável porque o limite de confiança é a sandbox, não a pasta.
// Da pasta compartilhada só vêm os ids da conta e da organização: outra sandbox pode ter
// escrito nela.
func (b Bootstrap) configureClaude() error {
	if b.ClaudeConfigDir == "" || b.ClaudeLoginDir == "" {
		return nil
	}
	if err := os.MkdirAll(b.ClaudeLoginDir, 0o700); err != nil {
		return fmt.Errorf("criando a pasta do login: %w", err)
	}
	credentials := filepath.Join(b.ClaudeLoginDir, claudecode.LoginFile)
	_, err := os.Stat(credentials)
	login, _ := readSaved(credentials) // sem ele, só os ids ficam de fora
	config := map[string]any{
		"hasCompletedOnboarding": err == nil,
		"projects":               map[string]any{b.Workdir: map[string]any{"hasTrustDialogAccepted": true}},
	}
	if account := claudecode.Account(login); account != nil {
		config["oauthAccount"] = account
	}
	data, jsonErr := json.Marshal(config)
	if jsonErr != nil {
		return jsonErr
	}
	return writeNew(filepath.Join(b.ClaudeConfigDir, ".claude.json"), data)
}

// writeNew grava um arquivo privado; se ele já existir, deixa como está.
func writeNew(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("criando a pasta de %s: %w", filepath.Base(path), err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("gravando %s: %w", filepath.Base(path), err)
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// configureDocker leva o proxy da sandbox aos builds e containers do Docker
// dela. Um config.json que já existe é da pessoa e não é alterado.
func (b Bootstrap) configureDocker() error {
	if b.DockerConfig == "" || b.DockerProxy == "" {
		return nil
	}
	proxy := resolveHost(b.DockerProxy)
	data, err := json.MarshalIndent(map[string]any{"proxies": map[string]any{"default": map[string]string{
		"httpProxy": proxy, "httpsProxy": proxy, "noProxy": b.DockerNoProxy,
	}}}, "", "  ")
	if err != nil {
		return err
	}
	return writeNew(b.DockerConfig, data)
}

// resolveHost troca o nome pelo IP: os containers do Docker não leem o
// /etc/hosts da sandbox, e nela não há DNS.
func resolveHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	addrs, err := net.LookupHost(u.Hostname())
	if err != nil || len(addrs) == 0 {
		return raw
	}
	u.Host = net.JoinHostPort(addrs[0], u.Port())
	return u.String()
}

// UseProxyByIP põe no ambiente o espelho de módulos Go pelo IP, para que o
// GOPROXY repassado a um build do Docker também funcione lá dentro. O IP entra no
// NO_PROXY porque o espelho só responde a pedidos diretos.
func UseProxyByIP() error {
	raw := os.Getenv("GOPROXY")
	resolved := resolveHost(raw)
	if resolved == raw {
		return nil
	}
	u, err := url.Parse(resolved)
	if err != nil {
		return fmt.Errorf("lendo o endereço do espelho Go: %w", err)
	}
	errs := []error{os.Setenv("GOPROXY", resolved)}
	for _, name := range []string{"NO_PROXY", "no_proxy"} {
		direct := u.Hostname()
		if current := os.Getenv(name); current != "" {
			direct = current + "," + direct
		}
		errs = append(errs, os.Setenv(name, direct))
	}
	return errors.Join(errs...)
}

// CredentialHelper faz o git pedir ao agentd, a cada uso, o token da sandbox, que
// só vale no Relay. Nada fica gravado na configuração.
func CredentialHelper(agentd, socket string) string {
	return "!" + shell.Quote(agentd) + " " + CredentialCommand + " " + shell.Quote(socket)
}

// gitViaRelay desvia o git do servidor da conta para o Relay. O endereço do
// repositório também entra como foi escrito: o git compara letra por letra.
func (b Bootstrap) gitViaRelay() ([][2]string, error) {
	if b.GitHost == "" {
		return nil, nil
	}
	relay, err := relayHTTPURL(b.RelayURL)
	if err != nil {
		return nil, err
	}
	origin := relay.Scheme + "://" + relay.Host
	settings := [][2]string{{"credential." + origin + ".helper", b.CredentialHelper}}
	if b.RelayCAFile != "" {
		settings = append(settings, [2]string{"http." + origin + "/.sslCAInfo", b.RelayCAFile})
	}
	hosts := []string{b.GitHost}
	if repo, err := url.Parse(b.RepoURL); err == nil && repo.Host != "" && repo.Host != b.GitHost {
		hosts = append(hosts, repo.Host)
	}
	for _, host := range hosts {
		settings = append(settings, [2]string{"url." + relay.JoinPath(protocol.AgentGitPath, host).String() + "/.insteadOf", "https://" + host + "/"})
	}
	return settings, nil
}

func (b Bootstrap) configureGit(ctx context.Context) error {
	// No Kubernetes, a raiz do volume é do root, e o git recusaria o repositório
	// inteiro por causa do dono da pasta.
	settings := [][2]string{{"safe.directory", b.Workdir}}
	if b.GitName != "" {
		settings = append(settings, [2]string{"user.name", b.GitName})
	}
	if b.GitEmail != "" {
		settings = append(settings, [2]string{"user.email", b.GitEmail})
	}
	viaRelay, err := b.gitViaRelay()
	if err != nil {
		return err
	}
	settings = append(settings, viaRelay...)
	for _, kv := range settings {
		if _, err := b.Git(ctx, b.Workdir, nil, "config", "--global", kv[0], kv[1]); err != nil {
			return fmt.Errorf("configurando o git (%s): %w", kv[0], err)
		}
	}
	return nil
}

// clone deixa no workspace o código pedido. existing diz que o repositório já estava lá.
func (b Bootstrap) clone(ctx context.Context) (existing bool, err error) {
	if b.RepoURL == "" {
		return false, nil
	}
	if isRepo(b.Workdir) {
		_ = os.Remove(filepath.Join(b.Workdir, clonedDir)) // vazia, se a sandbox caiu logo depois do clone
		if b.Saved != nil {
			return true, b.updateSaved(ctx)
		}
		return true, b.refreshCopy(ctx)
	}
	if b.Saved != nil {
		return false, errors.New("o workspace salvo no blueprint não é um repositório")
	}
	if done, err := b.finishClone(); done || err != nil {
		return false, err
	}
	// Discos formatados em ext4 nascem com esta pasta. Só sai se estiver vazia.
	_ = os.Remove(filepath.Join(b.Workdir, "lost+found"))
	if !isEmptyDir(b.Workdir) {
		return false, fmt.Errorf("workspace não está vazio e não é um repositório: clone ignorado")
	}
	// Arquivos grandes de versões antigas só descem se alguém precisar deles.
	args := []string{"clone", "--filter=blob:limit=1m"}
	if b.Branch != "" {
		args = append(args, "--branch", b.Branch)
	}
	args = append(args, b.RepoURL, cloningDir)
	if _, err := b.Git(ctx, b.Workdir, nil, args...); err != nil {
		_ = os.RemoveAll(filepath.Join(b.Workdir, cloningDir))
		return false, fmt.Errorf("clonando %s: %w", b.RepoURL, err)
	}
	if err := os.Rename(filepath.Join(b.Workdir, cloningDir), filepath.Join(b.Workdir, clonedDir)); err != nil {
		return false, err
	}
	_, err = b.finishClone()
	return false, err
}

// O clone nasce numa pasta à parte: se a sandbox cai no meio, um repositório pela
// metade não passa por pronto no próximo início.
const (
	cloningDir = ".remote-agents-cloning"
	clonedDir  = ".remote-agents-cloned"
)

// cloneFailureNote conta ao agente o que o git respondeu. Sem isto, o motivo ficava
// só no registro da sandbox, e a pessoa via um workspace vazio.
func cloneFailureNote(err error) string {
	reason := []rune(strings.Join(strings.Fields(err.Error()), " "))
	return "# Repositório incompleto\n\nO código não ficou como foi pedido nesta sandbox. " +
		"Conte à pessoa o motivo e espere instruções antes de trabalhar nele. O git respondeu: " + string(reason[:min(len(reason), 500)])
}

// finishClone põe no workspace o clone completo e joga fora o interrompido. O
// .git vai por último: enquanto ele não está lá, o próximo início continua daqui.
func (b Bootstrap) finishClone() (bool, error) {
	if err := os.RemoveAll(filepath.Join(b.Workdir, cloningDir)); err != nil {
		return false, err
	}
	from := filepath.Join(b.Workdir, clonedDir)
	entries, err := os.ReadDir(from)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, e := range entries {
		if e.Name() != ".git" {
			if err := os.Rename(filepath.Join(from, e.Name()), filepath.Join(b.Workdir, e.Name())); err != nil {
				return false, err
			}
		}
	}
	if err := os.Rename(filepath.Join(from, ".git"), filepath.Join(b.Workdir, ".git")); err != nil {
		return false, err
	}
	return true, errors.Join(os.Remove(from), b.markWorkspace())
}

// workspaceMark fica em .git e diz de qual sandbox é o workspace.
func (b Bootstrap) workspaceMark() string {
	return filepath.Join(b.Workdir, ".git", "remote-agents-sandbox")
}

func (b Bootstrap) markWorkspace() error {
	if b.SandboxID == "" {
		return nil
	}
	return os.WriteFile(b.workspaceMark(), []byte(b.SandboxID), 0o600)
}

// refreshCopy traz o código atual quando o workspace veio de um blueprint: a
// cópia está no commit e no branch em que a outra sandbox parou. Só age no
// primeiro início, e as mudanças que vieram junto ficam: só um conflito com o remoto a
// mantém no commit em que estava.
func (b Bootstrap) refreshCopy(ctx context.Context) error {
	owner, err := os.ReadFile(b.workspaceMark())
	if b.SandboxID == "" || string(owner) == b.SandboxID {
		return nil
	}
	if b.MovedFrom != "" {
		return b.markWorkspace()
	}
	if err != nil && !b.Trial { // workspace anterior a esta marca: pode ser o próprio
		return b.markWorkspace()
	}
	origin, err := b.Git(ctx, b.Workdir, nil, "config", "--get", "remote.origin.url")
	if err != nil || !b.RepoBase && !sameRepo(origin, b.RepoURL) {
		if b.Trial {
			return errors.New("o workspace salvo no blueprint não é deste repositório")
		}
		return b.markWorkspace()
	}
	if _, err := b.Git(ctx, b.Workdir, nil, "remote", "set-url", "origin", b.RepoURL); err != nil {
		return err
	}
	if _, err := b.Git(ctx, b.Workdir, nil, "fetch", "--prune", "origin"); err != nil {
		return fmt.Errorf("atualizando o workspace do blueprint: %w", err)
	}
	// Daqui em diante, repetir no próximo início atrapalharia o trabalho.
	if err := b.markWorkspace(); err != nil {
		return err
	}
	if b.RepoBase {
		for _, args := range [][]string{{"reset", "--hard"}, {"clean", "-fd"}} {
			if _, err := b.Git(ctx, b.Workdir, nil, args...); err != nil {
				return err
			}
		}
	}
	branch, err := b.targetBranch(ctx)
	if err != nil {
		return err
	}
	if err := b.switchKeeping(ctx, branch); err != nil {
		return fmt.Errorf("trocando o workspace do blueprint para %s: %w", branch, err)
	}
	return nil
}

// switchKeeping leva o workspace que veio de um blueprint à ponta de branch, com o que ele
// tem a mais. Recusa se o remoto mudou os mesmos arquivos, inclusive os ignorados. Os
// submódulos ficam no commit em que estão: quem os move é a preparação.
func (b Bootstrap) switchKeeping(ctx context.Context, branch string) error {
	_, err := b.Git(ctx, b.Workdir, nil, "checkout", "--no-overwrite-ignore", "--no-recurse-submodules", "-B", branch, "origin/"+branch)
	return err
}

// targetBranch é o branch pedido ou, sem um, o padrão do remoto.
func (b Bootstrap) targetBranch(ctx context.Context) (string, error) {
	if b.Branch != "" {
		return b.Branch, nil
	}
	head, err := b.Git(ctx, b.Workdir, nil, "rev-parse", "--abbrev-ref", "origin/HEAD")
	if err != nil {
		return "", fmt.Errorf("descobrindo o branch padrão: %w", err)
	}
	return strings.TrimPrefix(head, "origin/"), nil
}

// catchUp traz o código novo do remoto quando a sandbox volta intocada: sem
// mudanças nem commits locais, avançar é só fast-forward e nada se perde. É o
// caso das reservas dos gatilhos, que esperam desligadas até uma tarefa.
func (b Bootstrap) catchUp(ctx context.Context) error {
	changed, err := b.Git(ctx, b.Workdir, nil, "status", "--porcelain", "--untracked-files=no")
	if err != nil || changed != "" {
		return nil
	}
	head, err := b.Git(ctx, b.Workdir, nil, "rev-parse", "HEAD")
	if err != nil {
		return nil
	}
	if upstream, err := b.Git(ctx, b.Workdir, nil, "rev-parse", "@{upstream}"); err != nil || upstream != head {
		return nil // sem branch remoto, ou com trabalho local ainda não enviado
	}
	if _, err := b.Git(ctx, b.Workdir, nil, "fetch", "--prune", "origin"); err != nil {
		return fmt.Errorf("atualizando o workspace: %w", err)
	}
	if _, err := b.Git(ctx, b.Workdir, nil, "merge", "--ff-only", "@{upstream}"); err != nil {
		return fmt.Errorf("avançando o workspace para o remoto: %w", err)
	}
	return nil
}

// sameRepo compara dois endereços, sem o usuário e a senha que possam ter.
func sameRepo(a, b string) bool { return repoName(withoutUser(a)) == repoName(withoutUser(b)) }

func withoutUser(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}

// repoName iguala as formas de escrever a mesma URL.
func repoName(u string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimRight(u, "/"), ".git"))
}

func isRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func isEmptyDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) == 0
}

// WIPBranch é o branch onde fica o trabalho não commitado da sandbox.
func WIPBranch(sandboxID string) string { return "agent/wip/" + sandboxID }

// SaveWIP publica o estado atual da árvore de trabalho (inclusive arquivos
// novos) num commit em agent/wip/<sandbox>, sem trocar de branch nem alterar
// o índice do dev: usa um índice temporário. Devolve false quando não havia
// nada a salvar ou o workspace não é um repositório.
func SaveWIP(ctx context.Context, git Git, workdir, sandboxID string) (bool, error) {
	if git == nil {
		git = ExecGit
	}
	if !isRepo(workdir) {
		return false, nil
	}
	status, err := git(ctx, workdir, nil, "status", "--porcelain")
	if err != nil || status == "" {
		return false, err
	}
	tmp, err := os.CreateTemp("", "ra-wip-index-*")
	if err != nil {
		return false, err
	}
	tmp.Close()
	_ = os.Remove(tmp.Name()) // o git cria o índice do zero
	defer os.Remove(tmp.Name())
	env := []string{"GIT_INDEX_FILE=" + tmp.Name()}

	parent, parentErr := git(ctx, workdir, nil, "rev-parse", "--verify", "HEAD")
	if parentErr == nil {
		if _, err := git(ctx, workdir, env, "read-tree", "HEAD"); err != nil {
			return false, err
		}
	}
	if _, err := git(ctx, workdir, env, "add", "-A"); err != nil {
		return false, err
	}
	tree, err := git(ctx, workdir, env, "write-tree")
	if err != nil {
		return false, err
	}
	args := []string{"commit-tree", tree, "-m", "WIP automático da sandbox " + sandboxID}
	if parentErr == nil {
		args = append(args, "-p", parent)
	}
	commit, err := git(ctx, workdir, nil, args...)
	if err != nil {
		return false, err
	}
	if _, err := git(ctx, workdir, nil, "push", "--force", "origin", commit+":refs/heads/"+WIPBranch(sandboxID)); err != nil {
		return false, fmt.Errorf("enviando o WIP: %w", err)
	}
	return true, nil
}

// JoinNote acrescenta um aviso às instruções, separado por uma linha em branco.
func JoinNote(context, note string) string {
	if strings.TrimSpace(context) == "" {
		return note
	}
	return context + "\n\n" + note
}
