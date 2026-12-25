package controlplane

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"remote-agents/internal/adapter"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/controlplane/scm"
	"remote-agents/internal/protocol"
)

var envNamePattern = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)

// reservedEnv são variáveis que o usuário não pode sobrescrever.
func reservedEnv(name string) bool {
	switch {
	case strings.HasPrefix(name, "AGENTD_"), strings.HasPrefix(name, "CLAUDE_CONFIG"),
		strings.Contains(name, "PROXY"), name == "GITLAB_TOKEN", name == "GITLAB_HOST", name == "PATH", name == "HOME":
		return true
	}
	return false
}

// ValidEnvName informa se o nome é aceito como variável de ambiente do usuário.
func ValidEnvName(name string) bool {
	return envNamePattern.MatchString(name) && !reservedEnv(name)
}

// newSpec é buildSpec para um ambiente que ainda não existe: as regras podem ter
// mudado entre o pedido e a criação. O que já existe é refeito como era.
func (s *Service) newSpec(ctx context.Context, user User, sb Sandbox, bp Blueprint) (provider.Spec, error) {
	if err := s.checkBlueprint(ctx, sb.TeamID, bp, ""); err != nil {
		return provider.Spec{}, err
	}
	return s.buildSpec(ctx, user, sb, bp, true)
}

// buildSpec descreve a sandbox ao provider, sem a credencial dela, que create e
// remake acrescentam. blocks aplica as regras sobre as falhas das imagens.
func (s *Service) buildSpec(ctx context.Context, user User, sb Sandbox, bp Blueprint, blocks bool) (provider.Spec, error) {
	if sb.Reviewer() {
		bp = reviewerBlueprint(bp)
	}
	// A lista pode ter mudado entre o pedido e a criação.
	if err := s.accounts.CheckRepo(ctx, sb.RepoUse()); err != nil {
		return provider.Spec{}, err
	}
	env, err := s.userEnv(ctx, user, sb)
	if err != nil {
		return provider.Spec{}, err
	}
	saved := maps.Clone(env)
	agents, err := s.Agents(ctx)
	if err != nil {
		return provider.Spec{}, err
	}
	policy, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return provider.Spec{}, err
	}
	rules := policy.Rules
	if !blocks {
		rules = rules.withoutImageBlocks()
	}
	image := s.cfg.SandboxImage
	if bp.Image != "" {
		if image, err = s.images.Resolve(ctx, bp.ImageUse(), rules); err != nil {
			return provider.Spec{}, err
		}
	}
	installs, _, err := s.agentImages(ctx, agents, rules)
	if err != nil {
		return provider.Spec{}, err
	}
	browser := ""
	// A sandbox refeita sem o navegador ainda serve; a nova já foi recusada antes daqui.
	if s.browserAllowed(bp, policy.Sandbox) {
		if browser, err = s.resolveBrowser(ctx, rules); err != nil {
			return provider.Spec{}, err
		}
	}
	res := policy.Resources(bp, sb.Size)
	// As da plataforma vêm depois: as da pessoa não podem imitá-las.
	for _, vars := range []map[string]string{s.agentState(agents), {"AGENTD_AGENTS": s.sandboxAgents(agents)}, s.agentEnv(user, sb, bp, res, policy.Sandbox), s.authorshipEnv(ctx, sb), s.networkEnv()} {
		for k, v := range vars {
			if v != "" {
				env[k] = v
				delete(saved, k)
			}
		}
	}
	// O agentd busca a lista de agora a cada partida: com os nomes, ele tira daqui o que a
	// pessoa apagou depois. As de time e de repositório nunca vêm neste ambiente, que dura
	// tanto quanto o container.
	delete(saved, gitHostEnv)
	if len(saved) > 0 {
		env["AGENTD_USER_ENV"] = strings.Join(slices.Sorted(maps.Keys(saved)), ",")
	}
	spec := provider.Spec{
		SandboxID: sb.ID, OwnerID: user.ID, Env: env,
		Image: image, HelperImage: s.cfg.SandboxImage,
		MemoryMB: res.MemoryMB, CPUs: res.CPUs, DiskGB: bp.DiskGB, Docker: bp.Docker, Network: s.cfg.Network,
		WorkspaceVolume: WorkspaceVolume(sb.ID), WorkspaceMount: s.cfg.WorkspaceMount,
		HomeVolume: HomeVolume(sb.ID), HomeMount: s.cfg.HomeMount,
		LoginVolume: LoginVolume(user.ID), LoginMount: s.cfg.LoginMount,
		TemplateVolume: bp.TemplateVolume, Agents: installs, Browser: browser,
	}
	if sb.Trial() {
		trialSpec(&spec, sb, bp)
	}
	if sb.Reviewer() {
		s.reviewerSpec(&spec, sb, bp, policy.Review)
	}
	return spec, nil
}

const gitHostEnv = "AGENTD_GIT_HOST"

// userEnv são as variáveis que a pessoa salvou para todos os repositórios e o servidor da
// conta dela. As outras o agentd busca (StartingVariables).
func (s *Service) userEnv(ctx context.Context, user User, sb Sandbox) (map[string]string, error) {
	env := map[string]string{}
	if s.secrets == nil {
		return env, nil
	}
	// À de uma tarefa elas chegam pelo agentd: o ambiente do container não muda depois, e o
	// agente o lê mesmo quando a escolha fecha.
	if !sb.Locked() && sb.OwnVariables == nil {
		saved, err := s.secrets.Env(ctx, user.ID)
		if err != nil {
			return nil, fmt.Errorf("lendo os secrets do usuário: %w", err)
		}
		for k, v := range saved {
			if ValidEnvName(k) {
				env[k] = v
			}
		}
	}
	host, err := s.gitHost(ctx, sb)
	if err != nil {
		return nil, err
	}
	if host != "" {
		env[gitHostEnv] = host
	}
	return env, nil
}

// gitHost é o servidor cujo git passa pela plataforma; vazio, nenhum. Só o endereço sai
// daqui: o token fica no control plane, que o usa pela sandbox. Se falta escolher a conta,
// o git passa por lá do mesmo jeito e diz o motivo.
func (s *Service) gitHost(ctx context.Context, sb Sandbox) (string, error) {
	if sb.RepoURL == "" {
		return "", nil
	}
	var missing *AccountMissingError
	_, err := s.accounts.SandboxConnection(ctx, sb)
	if err != nil && !errors.As(err, &missing) {
		return "", err
	}
	if NoAccount(err) {
		return "", nil
	}
	return scm.Host(sb.RepoURL), nil
}

// agentEnv configura o agentd e os agentes. Valores vazios ficam de fora.
func (s *Service) agentEnv(user User, sb Sandbox, bp Blueprint, res Resources, allowed SandboxPolicy) map[string]string {
	saveWIP := ""
	if sb.SaveWIP {
		saveWIP = "true"
	}
	env := map[string]string{
		"AGENTD_SAVE_WIP":     saveWIP,
		"AGENTD_RELAY_URL":    s.cfg.AgentRelayURL,
		"AGENTD_RELAY_CA":     s.cfg.RelayCA,
		"AGENTD_STATE_DIR":    s.cfg.HomeMount,
		"AGENTD_SANDBOX_ID":   sb.ID,
		"AGENTD_WORKDIR":      s.cfg.WorkspaceMount,
		"AGENTD_SESSION_INIT": bp.SessionInit,
		"AGENTD_CONTEXT":      s.AgentContext(bp, res, allowed),
		"AGENTD_CONTEXT_ORG":  strings.TrimSpace(s.cfg.OrgContext),
		"AGENTD_RESOURCES":    res.JSON(),
		"AGENTD_SETUP":        bp.Setup,
		"AGENTD_REPO_URL":     sb.RepoURL,
		"AGENTD_REPO_BRANCH":  sb.Branch,
		"AGENTD_GIT_NAME":     user.Name,
		"AGENTD_GIT_EMAIL":    user.Email,
	}
	maps.Copy(env, s.adapterEnv())
	return env
}

// authorshipEnv diz ao agentd onde guardar a marca de cada sessão, para ela
// sobreviver a uma sandbox recriada, e a que vale nas que ele abre sozinho.
func (s *Service) authorshipEnv(ctx context.Context, sb Sandbox) map[string]string {
	env := map[string]string{"AGENTD_STATE_DIR": s.cfg.HomeMount}
	if trailers := s.defaultTrailers(ctx, sb); len(trailers) > 0 {
		data, _ := json.Marshal(trailers) // só textos: não falha
		env["AGENTD_GIT_TRAILERS"] = string(data)
	}
	return env
}

// AgentContext são as instruções de toda sandbox do blueprint com os recursos res
// e o que o time deixa, sem os perfis.
func (s *Service) AgentContext(bp Blueprint, res Resources, allowed SandboxPolicy) string {
	docker := ""
	if bp.Docker {
		docker = dockerContext
	}
	browser := ""
	if s.browserAllowed(bp, allowed) {
		browser = browserContext
	}
	return JoinContext(s.cfg.OrgContext, bp.Context, docker, browser, ResourcesContext(bp.Name, res), s.previewContext(allowed))
}

// OrgContext são as instruções da instalação, que vêm antes de todas.
func (s *Service) OrgContext() string { return s.cfg.OrgContext }

// adapterEnv são as pastas de cada agente nos volumes da pessoa: só o login é
// compartilhado entre as sandboxes dela.
func (s *Service) adapterEnv() map[string]string {
	env := map[string]string{}
	for _, ad := range adapter.All() {
		maps.Copy(env, ad.Env(s.cfg.HomeMount, s.cfg.LoginMount))
	}
	return env
}

// networkEnv manda o tráfego da sandbox pelo proxy de saída, menos o do Relay.
func (s *Service) networkEnv() map[string]string {
	proxyHost, goProxy := s.cfg.ProxyAddresses()
	direct := []string{s.cfg.RelayHost, "localhost", "127.0.0.1"}
	if proxyHost != "" {
		direct = append(direct, proxyHost)
	}
	env := map[string]string{"GOPROXY": goProxy}
	for name, value := range map[string]string{
		"HTTPS_PROXY": s.cfg.EgressProxy, "HTTP_PROXY": s.cfg.EgressProxy, "NO_PROXY": strings.Join(direct, ","),
	} {
		env[name], env[strings.ToLower(name)] = value, value
	}
	return env
}

// Recursos de uma sandbox cujo blueprint não os define.
const (
	defaultMemoryMB = 2048
	defaultCPUs     = 2
)

// resources diz quanta memória e quantos processadores a sandbox pode usar. Com
// Docker, agente e serviços dividem os recursos: o padrão é o dobro.
func resources(bp Blueprint) (memoryMB, cpus int) {
	memoryMB, cpus = defaultMemoryMB, defaultCPUs
	if bp.Docker {
		memoryMB, cpus = 2*memoryMB, 2*cpus
	}
	return cmp.Or(bp.MemoryMB, memoryMB), cmp.Or(bp.CPUs, cpus)
}

// Resources é o que uma sandbox do blueprint recebe.
type Resources struct {
	MemoryMB int `json:"memoryMb"`
	CPUs     int `json:"cpus"`
	// DiskGB é zero quando vale o padrão da instalação.
	DiskGB int  `json:"diskGb,omitempty"`
	Docker bool `json:"docker"`
}

// ResourcesOf diz o que a sandbox do blueprint recebe, já com os padrões.
func ResourcesOf(bp Blueprint) Resources {
	memoryMB, cpus := resources(bp)
	return Resources{MemoryMB: memoryMB, CPUs: cpus, DiskGB: bp.DiskGB, Docker: bp.Docker}
}

// resourcesFor diz o que a sandbox recebe agora, com o tamanho dela e a política
// do time.
func (s *Service) resourcesFor(ctx context.Context, sb Sandbox, bp Blueprint) (Resources, error) {
	p, err := s.PolicyFor(ctx, sb.TeamID)
	return p.Resources(bp, sb.Size), err
}

// BlueprintResources diz o que uma sandbox do time receberia com o blueprint e o
// tamanho.
func (s *Service) BlueprintResources(ctx context.Context, teamID string, bp Blueprint, size string) (Resources, error) {
	return s.resourcesFor(ctx, Sandbox{TeamID: teamID, Size: size}, bp)
}

// JSON é como o agentd recebe os recursos (AGENTD_RESOURCES).
func (r Resources) JSON() string {
	data, _ := json.Marshal(r) // só números e booleanos: não falha
	return string(data)
}

// Grows diz se to dá mais que r em alguma coisa (memória, processadores, disco
// ou Docker). Trocar de sandbox só faz sentido assim, e isso impede idas e voltas.
func (r Resources) Grows(to Resources) bool {
	return to.MemoryMB > r.MemoryMB || to.CPUs > r.CPUs || to.Docker && !r.Docker ||
		r.DiskGB > 0 && to.DiskGB > r.DiskGB
}

// ResourcesContext conta ao agente o que a sandbox tem e o que fazer quando
// não bastar: trocar de sandbox cedo custa menos que insistir num ambiente pequeno.
func ResourcesContext(blueprint string, r Resources) string {
	docker := "sem Docker"
	if r.Docker {
		docker = "com Docker (que fica com metade da memória e dos processadores)"
	}
	disk := ""
	if r.DiskGB > 0 {
		disk = fmt.Sprintf(", %d GB de disco", r.DiskGB)
	}
	return fmt.Sprintf(`## Recursos desta sandbox

Blueprint %s: %s de memória, %d processadores%s, %s.
O workspace (%s) fica num volume próprio: veja o espaço livre com `+"`df -h %s`"+`. O `+"`df /`"+` mostra o disco da máquina, não o seu.
Antes de começar, avalie se isso basta para o trabalho (subir uma stack com Docker, compilar algo grande, rodar muitos testes). Se não bastar, não insista: chame list_blueprints, escolha um com os recursos necessários e chame move_to_blueprint. A plataforma leva o workspace e esta conversa para a sandbox nova, e você continua de onde parou.`,
		blueprint, formatMemory(r.MemoryMB), r.CPUs, disk, docker, DefaultWorkspaceMount, DefaultWorkspaceMount)
}

// PreviewContext explica ao agente como a pessoa vê o que ele sobe.
const PreviewContext = `## Preview das portas

A pessoa abre no navegador, pela plataforma, as portas que você sobe nesta sandbox (cada porta ganha um endereço próprio). Ao subir uma aplicação para ela ver:
- passe a ela o endereço da interface, que list_preview_urls informa (só ela abre);
- a aplicação recebe "Host: localhost:<porta>", como no notebook;
- uma chamada do navegador para outra porta por endereço absoluto (ex.: http://localhost:8090/api) não funciona no preview: use caminhos relativos e o proxy do servidor de desenvolvimento (ex.: server.proxy do Vite).`

const browserContext = `## Navegador

Esta sandbox tem um navegador sem tela, nas ferramentas browser_* da plataforma. Depois de mudar uma tela, abra a aplicação nele (http://localhost:<porta>), confira o console e a rede com browser_logs e tire um print com browser_screenshot: a pessoa vê os prints na sessão.`

func (s *Service) previewContext(allowed SandboxPolicy) string {
	if !s.cfg.Preview || !allowed.Preview.Value {
		return ""
	}
	return PreviewContext
}

func formatMemory(mb int) string {
	if mb%1024 == 0 {
		return fmt.Sprintf("%d GB", mb/1024)
	}
	return fmt.Sprintf("%.1f GB", float64(mb)/1024)
}

// ProxyAddresses devolve o nome do proxy de saída, que a sandbox alcança direto,
// e o espelho de módulos Go que fica nele.
func (c Config) ProxyAddresses() (host, goProxy string) {
	u, err := url.Parse(c.EgressProxy)
	if err != nil || u.Host == "" {
		return "", ""
	}
	return u.Hostname(), strings.TrimSuffix(u.JoinPath(protocol.GoProxyPath).String(), "/")
}

// dockerContext conta ao agente o que ele tem e o que não adianta tentar.
const dockerContext = `## Docker

Esta sandbox tem um Docker só dela: use docker, docker compose e docker buildx normalmente para subir a stack e rodar testes de ponta a ponta. As imagens e os volumes sobrevivem à suspensão e são apagados com a sandbox.
A saída para a internet passa pelo proxy da empresa, já configurado para builds e containers; só os domínios liberados respondem. Em Dockerfile que baixa módulos Go, declare ARG GOPROXY e construa com --build-arg GOPROXY. Se um serviço chamar outro por HTTP e a resposta vier do proxy, inclua o nome do serviço em NO_PROXY e no_proxy no compose.`

// WorkspaceVolume é o nome do volume de código da sandbox.
func WorkspaceVolume(sandboxID string) string { return "ra-ws-" + sandboxID }

// HomeVolume é o nome do volume com a configuração e o histórico do client.
func HomeVolume(sandboxID string) string { return "ra-cfg-" + sandboxID }

// LoginVolume é o nome do volume com o login do client do usuário. O prefixo
// vem de quando a home inteira era compartilhada: quem já entrou continua.
func LoginVolume(userID string) string { return "ra-home-" + strings.ReplaceAll(userID, "-", "") }
