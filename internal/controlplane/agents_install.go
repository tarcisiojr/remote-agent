package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"remote-agents/internal/adapter"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

const (
	agentBuildTimeout  = 30 * time.Minute
	agentBuildMemoryMB = 4096
	agentBuildLogLimit = 16 << 10
)

// fromLine acha um FROM: a instalação são só os passos, sobre a imagem base.
var fromLine = regexp.MustCompile(`(?im)^\s*FROM\s`)

func checkInstall(install string) error {
	if strings.ContainsFunc(install, HiddenRune) {
		return fmt.Errorf("%w: a instalação tem caracteres invisíveis ou de controle", ErrInvalidInput)
	}
	if fromLine.MatchString(install) {
		return fmt.Errorf("%w: a instalação são só os passos (RUN, ENV...); a imagem de partida é a da plataforma", ErrInvalidInput)
	}
	return nil
}

// agentDockerfile monta a imagem do agente. Os passos rodam sobre a imagem
// base, com AGENT_HOME (e o prefixo do npm) no caminho em que o agente será
// montado; só essa pasta vai para a imagem final. Assim o agente vale em
// qualquer blueprint, sem reconstruí-lo.
func agentDockerfile(base string, a Agent) string {
	home := protocol.AgentsDir + "/" + a.ID
	binary := a.Args[0] // só letras, números e . _ + - (checkAgentArgs)
	return fmt.Sprintf(`FROM %[1]s AS install
ARG %[6]s=%[7]s
LABEL %[5]s=$%[6]s
USER root
ENV AGENT_HOME=%[2]s NPM_CONFIG_PREFIX=%[2]s PATH=%[2]s/bin:$PATH
RUN mkdir -p %[2]s/bin
%[3]s
RUN test -x %[2]s/bin/%[4]s || { echo "a instalação precisa deixar o executável %[4]s em $AGENT_HOME/bin"; exit 1; }
FROM scratch
COPY --from=install %[2]s /
`, base, home, a.Install, binary, provider.InstallStageLabel, provider.InstallStageArg, provider.InstallStageDefault)
}

// imageBuilder devolve quem constrói imagens nesta instalação, se houver.
func (s *Service) imageBuilder() (provider.ImageBuilder, bool) {
	builder, ok := s.prov.(provider.ImageBuilder)
	return builder, ok && builder.CanBuild()
}

// planInstall decide, ao salvar, se a instalação roda de novo: quando os passos
// mudam ou a última tentativa falhou. Sem passos, o agente vem do blueprint.
func (s *Service) planInstall(prev Agent, a *Agent) (bool, error) {
	a.Image, a.Proof, a.Build, a.BuildLog = prev.Image, prev.Proof, prev.Build, prev.BuildLog
	if prev.Build == AgentBuilding {
		return false, fmt.Errorf("%w: a instalação do agente ainda está rodando", ErrConflict)
	}
	if a.Install == "" {
		a.Image, a.Proof, a.Build, a.BuildLog = "", ImageProof{}, "", ""
		return false, nil
	}
	if a.Install == prev.Install && prev.Build != AgentFailed {
		return false, nil
	}
	if _, ok := s.imageBuilder(); !ok {
		return false, fmt.Errorf("%w: esta instalação não constrói imagens; deixe a instalação vazia e ponha o agente no blueprint", ErrInvalidInput)
	}
	a.Build, a.BuildLog = AgentBuilding, ""
	return true, nil
}

// startInstall constrói a imagem do agente em segundo plano. Até ela ficar
// pronta, vale a anterior.
func (s *Service) startInstall(from context.Context, a Agent) {
	builder, _ := s.imageBuilder()
	s.GoFrom(from, agentBuildTimeout, func(ctx context.Context) {
		tag := builder.ImageName(fmt.Sprintf("%s%s:%s", agentImagePrefix, a.ID, ids.Hex(4)))
		var log logTail
		s.awaitEgress(ctx, a.ID)
		proxyHost, goProxy := s.cfg.ProxyAddresses()
		built, err := builder.BuildImage(ctx, provider.BuildRequest{
			Tag: tag, Dockerfile: agentDockerfile(s.cfg.SandboxImage, a), Network: s.cfg.Network,
			Proxy: s.cfg.EgressProxy, NoProxy: proxyHost, GoProxy: goProxy, MemoryMB: agentBuildMemoryMB, Volume: true,
			// Sem cache: reinstalar baixa a versão nova, e um passo que falhou
			// sem acusar erro (curl | sh) não fica guardado.
			NoCache: true, Base: s.cfg.SandboxImage,
		}, &log)
		result := a
		result.Image, result.Proof = tag, ImageProof{Digest: built.Digest}
		if err == nil {
			result.Proof, err = s.images.Seal(ctx, result.ImageUse())
		}
		if err == nil {
			err = s.inspectAgent(ctx, result, built)
		}
		result.Build = AgentReady
		if err != nil {
			s.log.WarnContext(ctx, "agente não instalado", "agente", a.ID, "erro", err)
			_, _ = log.Write([]byte("\nErro: " + err.Error() + "\n"))
			result.Build = AgentFailed
		}
		// O resultado precisa ser gravado mesmo se o prazo do build acabou.
		done, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		result.BuildLog = log.String()
		s.finishInstall(done, builder, result)
	})
}

// inspectAgent verifica a imagem do agente com as regras da organização. Impedida, a
// instalação falha, e a anterior continua valendo.
func (s *Service) inspectAgent(ctx context.Context, a Agent, built provider.Built) error {
	if err := s.images.KeepBase(ctx, built.Base, built.BaseDigest); err != nil {
		return err
	}
	policy, err := s.PolicyFor(ctx, "")
	if err != nil {
		return err
	}
	// Contexto próprio: o build pode ter usado quase todo o prazo.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentBuildTimeout)
	defer cancel()
	return s.images.Inspect(ctx, a.ImageUse(), policy.Rules)
}

// egressSyncLimit é quanto a instalação espera o proxy de saída: algumas
// vezes o intervalo em que ele busca a allowlist.
const egressSyncLimit = 45 * time.Second

// UseEgressSync liga a espera pelo proxy de saída: wait volta quando ele já
// aplicou a allowlist de agora. Sem ela, a instalação começa na hora.
func (s *Service) UseEgressSync(wait func(ctx context.Context) error) { s.egressSync = wait }

// awaitEgress espera o proxy de saída conhecer os destinos da instalação
// (e os que o administrador acabou de liberar). Se ele não responder, a
// instalação segue: o log dela mostra o destino recusado.
func (s *Service) awaitEgress(ctx context.Context, agent string) {
	if s.egressSync == nil || s.cfg.EgressProxy == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, egressSyncLimit)
	defer cancel()
	if err := s.egressSync(ctx); err != nil {
		s.log.WarnContext(ctx, "instalação sem confirmação do proxy de saída", "agente", agent, "erro", err)
	}
}

// stateDir é a pasta do agente no volume de login da pessoa, que vale em todas as
// sandboxes dela.
func (s *Service) stateDir(a Agent) string { return s.cfg.LoginMount + "/" + a.ID }

// agentState são as variáveis que apontam a pasta de login de cada agente
// homologado que guarda estado. Cada sessão recebe a do agente dela; estas valem
// para o que roda fora disso (um agentd antigo, por exemplo). Se dois usam a
// mesma variável, fica a do agente padrão ou, sem ele, a do primeiro.
func (s *Service) agentState(agents []Agent) map[string]string {
	env := map[string]string{}
	for _, a := range agents {
		if _, taken := env[a.StateEnv]; a.Enabled && a.StateEnv != "" && (a.Default || !taken) {
			env[a.StateEnv] = s.stateDir(a)
		}
	}
	return env
}

// sandboxAgents são os agentes cadastrados e homologados, em JSON (AGENTD_AGENTS).
// Com eles, o agentd reabre depois de suspender uma sessão com a instalação e o
// login do agente dela. Só voltam as abertas com a linha exata do Claude Code: a de
// um cadastrado baseado nele leva opções a mais (LauncherOptions) e não é retomada.
func (s *Service) sandboxAgents(agents []Agent) string {
	var list []protocol.SessionAgent
	for _, a := range agents {
		if a.Enabled && a.Custom && a.LoginOf == "" {
			list = append(list, *s.sessionAgent(agents, a))
		}
	}
	if len(list) == 0 {
		return ""
	}
	data, _ := json.Marshal(list) // só textos e booleanos: não falha
	return string(data)
}

// finishInstall grava o resultado e apaga a imagem que deixou de valer. Se o
// agente foi apagado durante o build, a imagem nova também vai embora.
func (s *Service) finishInstall(ctx context.Context, builder provider.ImageBuilder, result Agent) {
	id, ready := result.ID, result.Build == AgentReady
	custom, err := s.store.CustomAgents(ctx)
	if err != nil {
		s.log.ErrorContext(ctx, "falha ao gravar a instalação do agente", "agente", id, "erro", err)
		return
	}
	i := slices.IndexFunc(custom, func(a Agent) bool { return a.ID == id })
	if i < 0 {
		s.dropAgentImage(ctx, builder, result.Image)
		return
	}
	a, old := custom[i], custom[i].Image
	a.Build, a.BuildLog = result.Build, result.BuildLog
	if ready {
		a.Image, a.Proof = result.Image, result.Proof
	}
	if err := s.store.SaveCustomAgent(ctx, a); err != nil {
		s.log.ErrorContext(ctx, "falha ao gravar a instalação do agente", "agente", id, "erro", err)
		return
	}
	if ready && old != "" {
		s.dropAgentImage(ctx, builder, old)
	} else if !ready {
		s.dropAgentImage(ctx, builder, result.Image)
	}
}

// dropAgentImage apaga a imagem de agente que ninguém mais monta. Se uma
// sandbox ainda a usa, ela fica na lista de sobras e sai depois, quando
// PruneAgentImages encontrar a sandbox apagada.
func (s *Service) dropAgentImage(ctx context.Context, builder provider.ImageBuilder, image string) {
	if builder == nil || image == "" {
		return
	}
	err := builder.RemoveImage(ctx, image)
	switch {
	case errors.Is(err, provider.ErrInUse):
		if err := s.store.AddAgentLeftover(ctx, image); err != nil {
			s.log.WarnContext(ctx, "imagem de agente em uso não guardada para remover depois", "imagem", image, "erro", err)
		}
	case err != nil && !errors.Is(err, provider.ErrNotFound):
		s.log.WarnContext(ctx, "imagem de agente não removida", "imagem", image, "erro", err)
	}
}

// PruneAgentImages tenta de novo remover as imagens de agentes que estavam
// em uso. Sai da lista a que foi removida ou já não existe; a que ainda está
// em uso, ou que falhou, espera a próxima vez.
func (s *Service) PruneAgentImages(ctx context.Context) error {
	builder, ok := s.imageBuilder()
	if !ok {
		return nil
	}
	leftovers, err := s.store.AgentLeftovers(ctx)
	if err != nil {
		return err
	}
	for _, image := range leftovers {
		err := builder.RemoveImage(ctx, image)
		switch {
		case err == nil || errors.Is(err, provider.ErrNotFound):
			if err := s.store.DeleteAgentLeftover(ctx, image); err != nil {
				return err
			}
		case !errors.Is(err, provider.ErrInUse):
			s.log.WarnContext(ctx, "imagem de agente não removida", "imagem", image, "erro", err)
		}
	}
	return nil
}

// agentImages são as instalações que uma sandbox nova monta: a de cada agente
// homologado que tem uma pronta, conferida. O que as regras impedem fica de fora, com o
// motivo em blocked, e deixa de constar como homologado em agents: um agente com falha
// não para quem usa os outros. A assinatura que não confere recusa a sandbox.
func (s *Service) agentImages(ctx context.Context, agents []Agent, rules Rules) (images []provider.AgentImage, blocked map[string]error, err error) {
	blocked = map[string]error{}
	for i, a := range agents {
		if !a.Enabled || a.Image == "" {
			continue
		}
		ref, err := s.images.Resolve(ctx, a.ImageUse(), rules)
		var refusal *ImageError
		if errors.As(err, &refusal) && refusal.ByRules() {
			blocked[a.ID], agents[i].Enabled = err, false
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		images = append(images, provider.AgentImage{ID: a.ID, Image: ref})
	}
	return images, blocked, nil
}

// agentFor é o agente que uma tarefa abriria na sandbox do blueprint, com esta escolha.
// Vazio se não há um homologado: abrir a sessão diz o motivo.
func (s *Service) agentFor(ctx context.Context, bp Blueprint, agent string) string {
	launch, err := s.sessionAgentCommand(ctx, bp, agent)
	if err != nil {
		return ""
	}
	return launch.agent.ID
}

// BlockedAgents diz por que as regras da organização deixam cada agente fora das
// sandboxes novas, pelo id. Os outros não aparecem.
func (s *Service) BlockedAgents(ctx context.Context, agents []Agent) (map[string]string, error) {
	var uses []ImageUse
	for _, a := range agents {
		if a.Custom && a.Image != "" {
			uses = append(uses, a.ImageUse())
		}
	}
	out := map[string]string{}
	if len(uses) == 0 {
		return out, nil
	}
	views, err := s.images.Views(ctx, uses)
	for i, v := range views {
		if v.BlockedReason != "" {
			out[uses[i].ID] = v.BlockedReason
		}
	}
	return out, err
}

// logTail guarda o fim da saída do build, sem cores nem caracteres de controle.
type logTail struct {
	mu   sync.Mutex
	data []byte
}

func (l *logTail) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.data = append(l.data, p...)
	if extra := len(l.data) - agentBuildLogLimit; extra > 0 {
		l.data = l.data[extra:]
	}
	return len(p), nil
}

var ansiCodes = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

func (l *logTail) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	text := ansiCodes.ReplaceAllString(strings.ToValidUTF8(string(l.data), ""), "")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if HiddenRune(r) || r == '\uFFFD' {
			return -1
		}
		return r
	}, text))
}

// ParseAgentImages lê a imagem de cada agente da plataforma no formato
// "id=imagem,id=imagem" (ex.: "claude=remote-agents/agent-claude:v1").
func ParseAgentImages(raw string) (map[string]string, error) {
	images := map[string]string{}
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item == "" {
			continue
		}
		id, image, _ := strings.Cut(item, "=")
		id, image = strings.TrimSpace(id), strings.TrimSpace(image)
		if _, known := adapter.ByID(id); !known || image == "" || strings.ContainsFunc(image, unicode.IsSpace) {
			return nil, fmt.Errorf("%w: imagem de agente inválida %q; use id=imagem, com id entre %s", ErrInvalidInput, item, strings.Join(adapter.IDs(), ", "))
		}
		images[id] = image
	}
	return images, nil
}
