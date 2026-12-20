package controlplane

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxBlueprintContext = 4000
	maxBlueprintSetup   = 8000
)

// ProposeBlueprintRequest é o blueprint que o agente sugere criar a partir da
// sandbox em que ele roda.
type ProposeBlueprintRequest struct {
	Name        string
	Description string
	Context     string
	// Setup é o script rodado a cada início das sandboxes do blueprint.
	Setup string
}

// AgentEnvironment é o que o agente pode saber sobre a sandbox em que roda.
type AgentEnvironment struct {
	SandboxID string
	RepoURL   string
	Branch    string
	Blueprint Blueprint
	// Variables são só os nomes: os valores já estão no ambiente da sandbox.
	Variables []string
	// Pending é a proposta que ainda espera o dono da sandbox, se houver.
	Pending *BlueprintProposal
}

// AgentSandbox devolve a sandbox de um agente e o dono dela. O id vem do token
// conferido pelo Relay, nunca de um argumento do agente.
func (s *Service) AgentSandbox(ctx context.Context, sandboxID string) (Sandbox, User, error) {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return Sandbox{}, User{}, err
	}
	if sb.State != StateRunning {
		return Sandbox{}, User{}, fmt.Errorf("%w: a sandbox não está rodando", ErrConflict)
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	return sb, owner, err
}

// AgentEnvironment descreve ao agente a própria sandbox.
func (s *Service) AgentEnvironment(ctx context.Context, sandboxID string) (AgentEnvironment, error) {
	sb, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return AgentEnvironment{}, err
	}
	env := AgentEnvironment{SandboxID: sb.ID, RepoURL: sb.RepoURL, Branch: sb.Branch, Variables: []string{}}
	if env.Blueprint, err = s.blueprint(ctx, sb.Blueprint); err != nil {
		return AgentEnvironment{}, err
	}
	if s.secrets != nil {
		vars, err := s.secrets.Env(ctx, owner.ID)
		if err != nil {
			return AgentEnvironment{}, fmt.Errorf("lendo as variáveis do usuário: %w", err)
		}
		for name := range vars {
			env.Variables = append(env.Variables, name)
		}
		sort.Strings(env.Variables)
	}
	proposals, err := s.store.ListProposals(ctx, owner.ID)
	if err != nil {
		return AgentEnvironment{}, err
	}
	for i := range proposals {
		if proposals[i].SandboxID == sb.ID {
			env.Pending = &proposals[i]
		}
	}
	return env, nil
}

// ProposeBlueprint registra a sugestão do agente; nada é criado até o dono da
// sandbox aprovar. Um blueprint vale para toda a equipe, e o agente pode estar
// sob influência de conteúdo não confiável (issues, repositórios).
func (s *Service) ProposeBlueprint(ctx context.Context, sandboxID string, req ProposeBlueprintRequest) (BlueprintProposal, error) {
	p := BlueprintProposal{
		SandboxID: sandboxID, Name: strings.TrimSpace(req.Name),
		Description: strings.TrimSpace(req.Description), Context: strings.TrimSpace(req.Context),
		Setup: strings.TrimSpace(req.Setup),
	}
	if err := validateBlueprintText(p.Name, p.Description, p.Context, p.Setup); err != nil {
		return BlueprintProposal{}, err
	}
	_, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return BlueprintProposal{}, err
	}
	return s.putProposal(ctx, owner, p)
}

// hiddenRune identifica caracteres que não aparecem para quem revisa um texto.
func hiddenRune(r rune) bool {
	return r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r))
}

// ProposeBlueprintChange registra uma mudança sugerida pelo agente nos arquivos
// de um blueprint que já existe. Como no resto, só vale depois de aprovada.
func (s *Service) ProposeBlueprintChange(ctx context.Context, sandboxID, id string, req UpdateBlueprintRequest) (BlueprintProposal, []string, error) {
	_, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return BlueprintProposal{}, nil, err
	}
	b, err := s.findBlueprint(ctx, owner, id)
	if err != nil {
		return BlueprintProposal{}, nil, err
	}
	if !editable(b, owner) {
		return BlueprintProposal{}, nil, fmt.Errorf("%w: a pessoa não pode editar %q; ela pode duplicá-lo em Configurações > Blueprints", ErrInvalidInput, b.Name)
	}
	_, warnings, err := s.checkVersion(ctx, owner, req)
	if err != nil {
		return BlueprintProposal{}, nil, err
	}
	p, err := s.putProposal(ctx, owner, BlueprintProposal{
		SandboxID: sandboxID, Name: b.Name, BlueprintID: id, BaseVersion: req.BaseVersion,
		Devcontainer: req.Devcontainer, Dockerfile: req.Dockerfile,
	})
	return p, warnings, err
}

// AgentBlueprints lista o que o dono da sandbox pode usar.
func (s *Service) AgentBlueprints(ctx context.Context, sandboxID string) ([]Blueprint, error) {
	_, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return nil, err
	}
	return s.UserBlueprints(ctx, owner)
}

// AgentBlueprint devolve ao agente os arquivos de um blueprint.
func (s *Service) AgentBlueprint(ctx context.Context, sandboxID, id string) (BlueprintDetail, error) {
	_, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return BlueprintDetail{}, err
	}
	return s.BlueprintDetail(ctx, owner, id)
}

func (s *Service) putProposal(ctx context.Context, owner User, p BlueprintProposal) (BlueprintProposal, error) {
	suffix, err := randomHex(8)
	if err != nil {
		return BlueprintProposal{}, err
	}
	p.ID, p.CreatedAt = "prp-"+suffix, s.now().UTC()
	if err := s.store.PutProposal(ctx, p); err != nil {
		return BlueprintProposal{}, err
	}
	s.Audit(ctx, owner, "blueprint.propose", p.SandboxID, p.Name)
	return p, nil
}

// validateBlueprintText limita os textos e recusa caracteres invisíveis: quem
// aprova uma proposta precisa enxergar tudo o que está aprovando.
func validateBlueprintText(name, desc, context, setup string) error {
	if name == "" || utf8.RuneCountInString(name) > maxBlueprintName || utf8.RuneCountInString(desc) > maxBlueprintDescription {
		return fmt.Errorf("%w: informe um nome de até %d caracteres e uma descrição de até %d",
			ErrInvalidInput, maxBlueprintName, maxBlueprintDescription)
	}
	if utf8.RuneCountInString(context) > maxBlueprintContext {
		return fmt.Errorf("%w: as instruções passam de %d caracteres", ErrInvalidInput, maxBlueprintContext)
	}
	if utf8.RuneCountInString(setup) > maxBlueprintSetup {
		return fmt.Errorf("%w: o script de preparação passa de %d caracteres", ErrInvalidInput, maxBlueprintSetup)
	}
	if strings.ContainsFunc(name+desc+context+setup, hiddenRune) {
		return fmt.Errorf("%w: o texto tem caracteres invisíveis ou de controle", ErrInvalidInput)
	}
	return nil
}

// Proposals lista as propostas feitas pelos agentes nas sandboxes do usuário.
func (s *Service) Proposals(ctx context.Context, user User) ([]BlueprintProposal, error) {
	return s.store.ListProposals(ctx, user.ID)
}

func (s *Service) proposal(ctx context.Context, user User, id string) (BlueprintProposal, error) {
	list, err := s.store.ListProposals(ctx, user.ID)
	if err != nil {
		return BlueprintProposal{}, err
	}
	for _, p := range list {
		if p.ID == id {
			return p, nil
		}
	}
	return BlueprintProposal{}, ErrNotFound
}

// ApproveProposal cria o blueprint proposto com o workspace atual da sandbox,
// ou aplica a mudança proposta. Se falhar, a proposta continua esperando.
func (s *Service) ApproveProposal(ctx context.Context, user User, id string) (Blueprint, error) {
	p, err := s.proposal(ctx, user, id)
	if err != nil {
		return Blueprint{}, err
	}
	bp, err := s.applyProposal(ctx, user, p)
	if err != nil {
		return Blueprint{}, err
	}
	// ErrNotFound: o agente trocou a proposta durante a cópia; a nova fica.
	if err := s.store.DeleteProposal(ctx, id); err != nil && !errors.Is(err, ErrNotFound) {
		s.log.Warn("proposta aprovada não removida", "proposta", id, "erro", err)
	}
	return bp, nil
}

func (s *Service) applyProposal(ctx context.Context, user User, p BlueprintProposal) (Blueprint, error) {
	if p.BlueprintID == "" {
		return s.SaveBlueprint(ctx, user, p.SandboxID, SaveBlueprintRequest{
			Name: p.Name, Description: p.Description, Context: p.Context, Setup: p.Setup,
		})
	}
	_, _, err := s.UpdateBlueprint(ctx, user, p.BlueprintID, UpdateBlueprintRequest{
		Devcontainer: p.Devcontainer, Dockerfile: p.Dockerfile, BaseVersion: p.BaseVersion,
	})
	if err != nil {
		return Blueprint{}, err
	}
	return s.findBlueprint(ctx, user, p.BlueprintID)
}

// RejectProposal descarta a proposta.
func (s *Service) RejectProposal(ctx context.Context, user User, id string) error {
	p, err := s.proposal(ctx, user, id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteProposal(ctx, id); err != nil {
		return err
	}
	s.Audit(ctx, user, "blueprint.reject", p.SandboxID, p.Name)
	return nil
}
