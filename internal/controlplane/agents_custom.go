package controlplane

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"remote-agents/internal/adapter"
)

// Limites do cadastro de agentes.
const (
	maxAgentArgs    = 20
	maxAgentArg     = 200
	maxAgentHosts   = 20
	maxAgentEnv     = 20
	maxAgentInstall = 8000
	maxAgentName    = 60
)

var (
	agentID     = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	agentBinary = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`)
	agentFlag   = regexp.MustCompile(`^--?[A-Za-z0-9][A-Za-z0-9-]{0,40}$`)
)

// SaveAgent cadastra (create) ou altera um agente. Um agente novo nasce fora
// da homologação: o administrador o liga quando ele estiver pronto.
func (s *Service) SaveAgent(ctx context.Context, user User, a Agent, create bool) (Agent, error) {
	if err := Authorize(user, ManageAgents, Organization); err != nil {
		return Agent{}, err
	}
	catalog, err := s.agentCatalog(ctx)
	if err != nil {
		return Agent{}, err
	}
	if err := checkAgentSlot(catalog, a.ID, create); err != nil {
		return Agent{}, err
	}
	if a, err = cleanAgent(a); err != nil {
		return Agent{}, err
	}
	if slices.ContainsFunc(catalog, func(c Agent) bool { return c.ID != a.ID && c.Command == a.Command }) {
		return Agent{}, fmt.Errorf("%w: outro agente já usa o comando %s", ErrInvalidInput, a.Command)
	}
	if len(a.Login) > 0 && slices.ContainsFunc(catalog, func(c Agent) bool { return c.ID == a.ID+loginSuffix && c.LoginOf != a.ID }) {
		return Agent{}, fmt.Errorf("%w: o login deste agente usaria o identificador %s, que já é de outro", ErrConflict, a.ID+loginSuffix)
	}
	prev := catalogAgent(catalog, a.ID)
	install, err := s.planInstall(prev, &a)
	if err != nil {
		return Agent{}, err
	}
	a.Custom, a.UpdatedBy, a.UpdatedAt = true, user.Name, s.now()
	if err := s.store.SaveCustomAgent(ctx, a); err != nil {
		return Agent{}, err
	}
	s.Audit(ctx, user, "agents.save", a.ID, auditLine(a.Name+": "+a.Command))
	if install {
		s.startInstall(a)
	} else if prev.Image != a.Image {
		builder, _ := s.imageBuilder()
		s.dropAgentImage(ctx, builder, prev.Image)
	}
	return a, nil
}

// catalogAgent devolve o agente do catálogo com o id; o valor zero se não houver.
func catalogAgent(catalog []Agent, id string) Agent {
	if i := slices.IndexFunc(catalog, func(c Agent) bool { return c.ID == id }); i >= 0 {
		return catalog[i]
	}
	return Agent{}
}

// checkAgentSlot confere o id: novo e livre, ou um cadastrado que existe.
func checkAgentSlot(catalog []Agent, id string, create bool) error {
	i := slices.IndexFunc(catalog, func(c Agent) bool { return c.ID == id })
	switch {
	case create && !agentID.MatchString(id):
		return fmt.Errorf("%w: o identificador usa letras minúsculas, números e hífens (2 a 31)", ErrInvalidInput)
	case create && i >= 0:
		return fmt.Errorf("%w: já existe um agente %q", ErrConflict, id)
	case !create && (i < 0 || catalog[i].LoginOf != ""): // a entrada de login muda com o agente dela
		return ErrNotFound
	case !create && !catalog[i].Custom:
		return fmt.Errorf("%w: os agentes que vêm com a plataforma não mudam", ErrForbidden)
	}
	return nil
}

// cleanAgent valida e normaliza o que o administrador informou.
func cleanAgent(a Agent) (Agent, error) {
	a.Name = strings.Join(strings.Fields(a.Name), " ")
	if err := checkNote(a.Name, maxAgentName, "o nome"); err != nil {
		return a, err
	}
	if err := checkAgentArgs(a.Args); err != nil {
		return a, err
	}
	a.Command = commandLine(a.Args)
	if _, known := adapter.ByID(a.Base); a.Base != "" && !known {
		return a, fmt.Errorf("%w: a base deve ser %s ou nenhuma", ErrInvalidInput, strings.Join(adapter.IDs(), ", "))
	}
	if err := checkAgentPrompt(&a); err != nil {
		return a, err
	}
	var err error
	if a.Hosts, err = cleanAgentHosts(a.Hosts); err != nil {
		return a, err
	}
	if err := checkAgentEnv(a.Env); err != nil {
		return a, err
	}
	if a.Env == nil {
		a.Env = []string{} // a interface lê uma lista, nunca null
	}
	if a.InstallHosts, err = cleanAgentHosts(a.InstallHosts); err != nil {
		return a, err
	}
	if err := checkAgentLogin(&a); err != nil {
		return a, err
	}
	if a.StateEnv != "" && !ValidEnvName(a.StateEnv) {
		return a, fmt.Errorf("%w: variável de estado %q inválida (use MAIÚSCULAS, números e _; as da plataforma são reservadas)", ErrInvalidInput, a.StateEnv)
	}
	a.Install = strings.TrimSpace(a.Install)
	if utf8.RuneCountInString(a.Install) > maxAgentInstall {
		return a, fmt.Errorf("%w: a instalação passa de %d caracteres", ErrInvalidInput, maxAgentInstall)
	}
	return a, checkInstall(a.Install)
}

// checkAgentLogin confere o comando de login: o mesmo executável do agente,
// com outras opções. A entrada de login é derivada, nunca informada.
func checkAgentLogin(a *Agent) error {
	a.LoginOf = ""
	if len(a.Login) == 0 {
		a.Login = nil
		return nil
	}
	if err := checkAgentArgs(a.Login); err != nil {
		return err
	}
	if a.Login[0] != a.Args[0] {
		return fmt.Errorf("%w: o login usa o mesmo executável do agente (%s)", ErrInvalidInput, a.Args[0])
	}
	if commandLine(a.Login) == a.Command {
		return fmt.Errorf("%w: o comando de login precisa ser diferente do comando do agente", ErrInvalidInput)
	}
	return nil
}

// checkAgentArgs exige um executável pelo nome (sem caminho, que viria da
// pasta do agente) e opções legíveis: tudo vai entre aspas, mas um caractere
// de controle esconderia o que a sessão roda.
func checkAgentArgs(args []string) error {
	if len(args) == 0 || len(args) > maxAgentArgs {
		return fmt.Errorf("%w: informe o executável e até %d opções", ErrInvalidInput, maxAgentArgs-1)
	}
	if !agentBinary.MatchString(args[0]) {
		return fmt.Errorf("%w: o executável é só o nome, como opencode (letras, números, . _ + -)", ErrInvalidInput)
	}
	for _, arg := range args[1:] {
		if arg == "" || utf8.RuneCountInString(arg) > maxAgentArg || strings.ContainsFunc(arg, HiddenRune) {
			return fmt.Errorf("%w: cada opção tem de 1 a %d caracteres visíveis", ErrInvalidInput, maxAgentArg)
		}
	}
	return nil
}

func checkAgentPrompt(a *Agent) error {
	switch a.Prompt {
	case PromptArgument, PromptNone:
		a.PromptFlag = ""
	case PromptOption:
		if !agentFlag.MatchString(a.PromptFlag) {
			return fmt.Errorf("%w: informe a opção da primeira mensagem, como --prompt", ErrInvalidInput)
		}
	default:
		return fmt.Errorf("%w: a primeira mensagem vai como argumento, por uma opção ou não vai", ErrInvalidInput)
	}
	return nil
}

func cleanAgentHosts(raw []string) ([]string, error) {
	if len(raw) > maxAgentHosts {
		return nil, fmt.Errorf("%w: até %d destinos", ErrInvalidInput, maxAgentHosts)
	}
	hosts := make([]string, 0, len(raw))
	for _, r := range raw {
		h, err := NormalizeHost(r)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	return hosts, nil
}

func checkAgentEnv(env []string) error {
	if len(env) > maxAgentEnv {
		return fmt.Errorf("%w: até %d variáveis", ErrInvalidInput, maxAgentEnv)
	}
	for _, name := range env {
		if !ValidEnvName(name) {
			return fmt.Errorf("%w: variável %q inválida (use MAIÚSCULAS, números e _)", ErrInvalidInput, name)
		}
	}
	return nil
}

// DeleteAgent apaga um agente cadastrado e o tira da homologação. O padrão
// não sai antes de outro assumir.
func (s *Service) DeleteAgent(ctx context.Context, user User, id string) error {
	if err := Authorize(user, ManageAgents, Organization); err != nil {
		return err
	}
	catalog, err := s.agentCatalog(ctx)
	if err != nil {
		return err
	}
	if err := checkAgentSlot(catalog, id, false); err != nil {
		return err
	}
	settings, err := s.agentSettings(ctx)
	if err != nil {
		return err
	}
	if settings.Default == id {
		return fmt.Errorf("%w: torne outro agente o padrão antes de apagar este", ErrConflict)
	}
	if i := slices.Index(settings.Enabled, id); i >= 0 {
		settings.Enabled = slices.Delete(settings.Enabled, i, i+1)
		if err := s.store.SetAgentSettings(ctx, &settings); err != nil {
			return err
		}
	}
	if err := s.store.DeleteCustomAgent(ctx, id); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	// Uma instalação em andamento apaga a própria imagem ao terminar.
	builder, _ := s.imageBuilder()
	s.dropAgentImage(ctx, builder, catalogAgent(catalog, id).Image)
	s.Audit(ctx, user, "agents.delete", id, "")
	return nil
}
