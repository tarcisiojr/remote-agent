package blueprints

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

const (
	maxBlueprintContext = 4000
	maxBlueprintSetup   = 8000
)

// ProposeRequest é o blueprint que o agente sugere criar a partir da
// sandbox em que ele roda.
type ProposeRequest struct {
	Name        string
	Description string
	Context     string
	// Setup é o script rodado a cada início das sandboxes do blueprint.
	Setup string
}

// Environment é o que o agente pode saber sobre a sandbox em que roda.
type Environment struct {
	SandboxID string
	RepoURL   string
	Branch    string
	Blueprint cp.Blueprint
	// Variables são só os nomes: os valores já estão no ambiente da sandbox.
	Variables []string
	// Network são os destinos da internet que ela alcança.
	Network []string
	// Pending é a proposta que ainda espera o dono da sandbox, se houver.
	Pending *cp.BlueprintProposal
}

// Environment descreve ao agente a própria sandbox.
func (s *Service) AgentEnvironment(ctx context.Context, sandboxID string) (Environment, error) {
	sb, owner, err := s.sandboxes.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return Environment{}, err
	}
	env := Environment{SandboxID: sb.ID, RepoURL: sb.RepoURL, Branch: sb.Branch, Variables: []string{}}
	if env.Blueprint, err = s.ByID(ctx, sb.Blueprint); err != nil {
		return Environment{}, err
	}
	if env.Network, err = s.sandboxes.Network().SandboxHosts(ctx, sb); err != nil {
		return Environment{}, err
	}
	if env.Variables, err = s.sandboxes.AgentVariables(ctx, sb, owner); err != nil {
		return Environment{}, err
	}
	proposals, err := s.store.ListProposals(ctx, owner.ID)
	if err != nil {
		return Environment{}, err
	}
	for i := range proposals {
		if proposals[i].SandboxID == sb.ID {
			env.Pending = &proposals[i]
		}
	}
	return env, nil
}

// Propose registra a sugestão do agente; nada é criado até o dono da
// sandbox aprovar. Um blueprint vale para toda a equipe, e o agente pode estar
// sob influência de conteúdo não confiável (issues, repositórios).
func (s *Service) Propose(ctx context.Context, sandboxID string, req ProposeRequest) (cp.BlueprintProposal, error) {
	p := cp.BlueprintProposal{
		SandboxID: sandboxID, Name: strings.TrimSpace(req.Name),
		Description: strings.TrimSpace(req.Description), Context: strings.TrimSpace(req.Context),
		Setup: strings.TrimSpace(req.Setup),
	}
	if err := validateBlueprintText(p.Name, p.Description, p.Context, p.Setup); err != nil {
		return cp.BlueprintProposal{}, err
	}
	_, owner, err := s.sandboxes.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return cp.BlueprintProposal{}, err
	}
	if err := s.refuseSavedValues(ctx, owner, p.Name, p.Description, p.Context, p.Setup); err != nil {
		return cp.BlueprintProposal{}, err
	}
	return s.putProposal(ctx, owner, p)
}

// refuseSavedValues impede que o valor de uma variável vá para um blueprint, que mais
// gente lê e usa.
func (s *Service) refuseSavedValues(ctx context.Context, owner cp.User, texts ...string) error {
	name, err := s.sandboxes.SavedValueIn(ctx, owner.ID, strings.Join(texts, "\n"))
	if err == nil && name != "" {
		err = fmt.Errorf("%w: a proposta tem o valor da variável %s; use só o nome dela", cp.ErrInvalidInput, name)
	}
	return err
}

// ProposeChange registra uma mudança sugerida pelo agente nos arquivos
// de um blueprint que já existe. Como no resto, só vale depois de aprovada.
func (s *Service) ProposeChange(ctx context.Context, sandboxID, id string, req UpdateRequest) (cp.BlueprintProposal, []string, error) {
	_, owner, err := s.sandboxes.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return cp.BlueprintProposal{}, nil, err
	}
	b, err := s.find(ctx, owner, id)
	if err != nil {
		return cp.BlueprintProposal{}, nil, err
	}
	if !editable(b, owner) {
		return cp.BlueprintProposal{}, nil, fmt.Errorf("%w: a pessoa não pode editar %q; ela pode duplicá-lo em Configurações > Blueprints", cp.ErrInvalidInput, b.Name)
	}
	if err := s.refuseSavedValues(ctx, owner, req.Devcontainer, req.Dockerfile); err != nil {
		return cp.BlueprintProposal{}, nil, err
	}
	_, warnings, err := s.checkVersion(ctx, owner, req)
	if err != nil {
		return cp.BlueprintProposal{}, nil, err
	}
	p, err := s.putProposal(ctx, owner, cp.BlueprintProposal{
		SandboxID: sandboxID, Name: b.Name, BlueprintID: id, BaseVersion: req.BaseVersion,
		Devcontainer: req.Devcontainer, Dockerfile: req.Dockerfile,
	})
	return p, warnings, err
}

// AgentList lista o que o dono da sandbox pode usar.
func (s *Service) AgentList(ctx context.Context, sandboxID string) ([]cp.Blueprint, error) {
	_, owner, err := s.sandboxes.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return nil, err
	}
	return s.ForUser(ctx, owner)
}

// AgentRead devolve ao agente os arquivos de um blueprint.
func (s *Service) AgentRead(ctx context.Context, sandboxID, id string) (Detail, error) {
	_, owner, err := s.sandboxes.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return Detail{}, err
	}
	return s.Detail(ctx, owner, id)
}

func (s *Service) putProposal(ctx context.Context, owner cp.User, p cp.BlueprintProposal) (cp.BlueprintProposal, error) {
	p.ID, p.CreatedAt = ids.New("prp-"), s.now().UTC()
	if err := s.store.PutProposal(ctx, p); err != nil {
		return cp.BlueprintProposal{}, err
	}
	s.sandboxes.Audit(ctx, owner, "blueprint.propose", p.SandboxID, p.Name)
	return p, nil
}

// validateBlueprintText limita os textos e recusa caracteres invisíveis: quem
// aprova uma proposta precisa enxergar tudo o que está aprovando.
func validateBlueprintText(name, desc, context, setup string) error {
	if name == "" || utf8.RuneCountInString(name) > maxBlueprintName || utf8.RuneCountInString(desc) > maxBlueprintDescription {
		return fmt.Errorf("%w: informe um nome de até %d caracteres e uma descrição de até %d",
			cp.ErrInvalidInput, maxBlueprintName, maxBlueprintDescription)
	}
	if utf8.RuneCountInString(context) > maxBlueprintContext {
		return fmt.Errorf("%w: as instruções passam de %d caracteres", cp.ErrInvalidInput, maxBlueprintContext)
	}
	if utf8.RuneCountInString(setup) > maxBlueprintSetup {
		return fmt.Errorf("%w: o script de preparação passa de %d caracteres", cp.ErrInvalidInput, maxBlueprintSetup)
	}
	if strings.ContainsFunc(name+desc+context+setup, cp.HiddenRune) {
		return fmt.Errorf("%w: o texto tem caracteres invisíveis ou de controle", cp.ErrInvalidInput)
	}
	return nil
}

// Proposals lista as propostas feitas pelos agentes nas sandboxes do usuário.
func (s *Service) Proposals(ctx context.Context, user cp.User) ([]cp.BlueprintProposal, error) {
	return s.store.ListProposals(ctx, user.ID)
}

func (s *Service) proposal(ctx context.Context, user cp.User, id string) (cp.BlueprintProposal, error) {
	list, err := s.store.ListProposals(ctx, user.ID)
	if err != nil {
		return cp.BlueprintProposal{}, err
	}
	for _, p := range list {
		if p.ID == id {
			return p, nil
		}
	}
	return cp.BlueprintProposal{}, cp.ErrNotFound
}

// ApproveProposal cria o blueprint proposto com o workspace atual da sandbox,
// ou aplica a mudança proposta. Se falhar, a proposta continua esperando.
func (s *Service) ApproveProposal(ctx context.Context, user cp.User, id, testRepo string) (cp.Blueprint, error) {
	p, err := s.proposal(ctx, user, id)
	if err != nil {
		return cp.Blueprint{}, err
	}
	bp, err := s.applyProposal(ctx, user, p, testRepo)
	if err != nil {
		return cp.Blueprint{}, err
	}
	// ErrNotFound: o agente trocou a proposta durante a cópia; a nova fica.
	if err := s.store.DeleteProposal(ctx, id); err != nil && !errors.Is(err, cp.ErrNotFound) {
		s.log.WarnContext(ctx, "proposta aprovada não removida", "proposta", id, "erro", err)
	}
	return bp, nil
}

func (s *Service) applyProposal(ctx context.Context, user cp.User, p cp.BlueprintProposal, testRepo string) (cp.Blueprint, error) {
	if p.BlueprintID == "" {
		return s.Save(ctx, user, p.SandboxID, SaveRequest{
			Name: p.Name, Description: p.Description, Context: p.Context, Setup: p.Setup, sandboxTeam: true,
		})
	}
	_, _, err := s.Update(ctx, user, p.BlueprintID, UpdateRequest{
		Devcontainer: p.Devcontainer, Dockerfile: p.Dockerfile, BaseVersion: p.BaseVersion, TestRepo: testRepo,
	})
	if err != nil {
		return cp.Blueprint{}, err
	}
	return s.find(ctx, user, p.BlueprintID)
}

// RejectProposal descarta a proposta.
func (s *Service) RejectProposal(ctx context.Context, user cp.User, id string) error {
	p, err := s.proposal(ctx, user, id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteProposal(ctx, id); err != nil {
		return err
	}
	s.sandboxes.Audit(ctx, user, "blueprint.reject", p.SandboxID, p.Name)
	return nil
}
