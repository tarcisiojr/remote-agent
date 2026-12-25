package controlplane

import (
	"context"
	"errors"
	"fmt"

	"remote-agents/internal/controlplane/provider"
)

// SandboxRules é o que a organização ou o time escolhe sobre as sandboxes. Campo
// ausente herda: no time, da organização; na organização, o padrão, que permite, menos em
// PublishPrints, Editor e WebEditor. O time só desliga, encurta e reduz. ConfirmLogin,
// que protege, ele só liga.
type SandboxRules struct {
	// Docker deixa criar sandboxes de blueprints com Docker. As que já existem
	// ficam como estão.
	Docker *bool `json:"docker,omitempty"`
	// Preview deixa a pessoa abrir no navegador as portas da sandbox dela.
	Preview *bool `json:"preview,omitempty"`
	// Browser deixa o agente usar o navegador da sandbox, nos blueprints que o ligam.
	Browser *bool `json:"browser,omitempty"`
	// TeamVariables deixa as sandboxes do time receberem as variáveis dele.
	TeamVariables *bool `json:"teamVariables,omitempty"`
	// TaskVariables deixa as tarefas de gatilhos e agendamentos receberem as variáveis do
	// dono que ele escolheu. Sem ela, não recebem nenhuma.
	TaskVariables *bool `json:"taskVariables,omitempty"`
	// PublishPrints deixa o agente publicar sozinho, no MR da tarefa, os prints que tirou,
	// nos gatilhos que o ligam. Ao contrário das outras, vem desligada.
	PublishPrints *bool `json:"publishPrints,omitempty"`
	// Editor deixa a pessoa abrir a sandbox dela no editor da máquina, o que lhe dá um shell.
	// Também vem desligada.
	Editor *bool `json:"editor,omitempty"`
	// EditorSeconds é por quanto tempo vale cada acesso.
	EditorSeconds *int64 `json:"editorSeconds,omitempty"`
	// WebEditor deixa a pessoa abrir o workspace da sandbox dela num editor no navegador, sem
	// terminal. Também vem desligada, e não depende de Editor.
	WebEditor *bool `json:"webEditor,omitempty"`
	// WebEditorSeconds é por quanto tempo vale cada um.
	WebEditorSeconds *int64 `json:"webEditorSeconds,omitempty"`
	// WebEditorMemoryMB é a memória de cada um, fora a da sandbox.
	WebEditorMemoryMB *int64 `json:"webEditorMemoryMb,omitempty"`
	// ConfirmLogin pergunta à pessoa quando o login de um agente passa a ser de outra conta, e
	// não liga sandbox nenhuma dela até a resposta. O time só a liga.
	ConfirmLogin *bool `json:"confirmLogin,omitempty"`
}

// SandboxPolicy é o que as sandboxes podem ter, com a origem de cada valor.
type SandboxPolicy struct {
	Docker  Toggle `json:"docker"`
	Preview Toggle `json:"preview"`
	Browser Toggle `json:"browser"`

	TeamVariables Toggle `json:"teamVariables"`
	TaskVariables Toggle `json:"taskVariables"`
	PublishPrints Toggle `json:"publishPrints"`

	Editor        Toggle  `json:"editor"`
	EditorSeconds Setting `json:"editorSeconds"`

	WebEditor         Toggle  `json:"webEditor"`
	WebEditorSeconds  Setting `json:"webEditorSeconds"`
	WebEditorMemoryMB Setting `json:"webEditorMemoryMb"`
	// ConfirmLogin diz se a troca de conta do login de um agente espera a pessoa.
	ConfirmLogin Toggle `json:"confirmLogin"`
}

// EffectiveSandbox junta a organização e o time. team nil é um recurso pessoal.
func EffectiveSandbox(org SandboxRules, team *SandboxRules) SandboxPolicy {
	if team == nil {
		team = &SandboxRules{}
	}
	rule := func(standard bool, org, team *bool) Toggle {
		value, origin := effective(standard, org, nil)
		return onlyOff(Toggle{value, origin}, team)
	}
	size := func(standard int64, org, team *int64) Setting {
		value, origin := effective(standard, org, nil)
		return atMost(Setting{value, origin}, team)
	}
	confirm, from := effective(true, org.ConfirmLogin, nil)
	return SandboxPolicy{
		Editor: rule(false, org.Editor, team.Editor), EditorSeconds: size(defaultEditorSeconds, org.EditorSeconds, team.EditorSeconds),
		WebEditor: rule(false, org.WebEditor, team.WebEditor), WebEditorSeconds: size(defaultWebEditorSeconds, org.WebEditorSeconds, team.WebEditorSeconds),
		WebEditorMemoryMB: size(defaultWebEditorMemoryMB, org.WebEditorMemoryMB, team.WebEditorMemoryMB),
		Docker:            rule(true, org.Docker, team.Docker), Preview: rule(true, org.Preview, team.Preview), Browser: rule(true, org.Browser, team.Browser),
		PublishPrints: rule(false, org.PublishPrints, team.PublishPrints),
		TeamVariables: rule(true, org.TeamVariables, team.TeamVariables),
		TaskVariables: rule(true, org.TaskVariables, team.TaskVariables),
		ConfirmLogin:  onlyOn(Toggle{confirm, from}, team.ConfirmLogin),
	}
}

// CheckBlueprint recusa uma sandbox nova de um blueprint com o que as regras não
// deixam.
func (p SandboxPolicy) CheckBlueprint(bp Blueprint) error {
	if bp.Docker && !p.Docker.Value { // a mesma recusa ao criar, trocar e refazer
		return fmt.Errorf("%w: %s não deixa criar sandboxes com Docker; escolha um blueprint sem ele", ErrInvalidInput, p.Docker.Origin.who())
	}
	if bp.Browser && !p.Browser.Value {
		return fmt.Errorf("%w: %s não deixa usar o navegador nas sandboxes; escolha um blueprint sem ele", ErrInvalidInput, p.Browser.Origin.who())
	}
	return nil
}

// DockerGainedError recusa refazer uma sandbox que nasceu sem Docker, porque o
// blueprint dela o ganhou depois e as regras não o deixam.
type DockerGainedError struct{ Origin PolicyOrigin }

func (e *DockerGainedError) Error() string {
	return "o blueprint ganhou Docker depois que ela foi criada, e " + e.Origin.who() + " não deixa usá-lo. O que está guardado continua lá. Tire o Docker do blueprint ou peça a quem administra a plataforma que libere a regra; só então retome-a"
}

func (e *DockerGainedError) Unwrap() error { return ErrInvalidInput }

// CheckTeamBlueprint diz se uma sandbox nova do time pode usar o blueprint numa tarefa
// do agente (vazio: o do ambiente).
func (s *Service) CheckTeamBlueprint(ctx context.Context, teamID, blueprintID, agent string) error {
	bp, err := s.blueprints.ByID(ctx, blueprintID)
	if err != nil {
		return err
	}
	return s.checkBlueprint(ctx, teamID, bp, s.agentFor(ctx, bp, agent))
}

func (s *Service) checkBlueprint(ctx context.Context, teamID string, bp Blueprint, agent string) error {
	p, err := s.PolicyFor(ctx, teamID)
	if err != nil {
		return err
	}
	if err := p.Sandbox.CheckBlueprint(bp); err != nil {
		return err
	}
	return s.checkImages(ctx, bp, agent, p.Rules)
}

// CheckReserve diz se a reserva ainda pode ser entregue a uma tarefa: o blueprint
// pode ter deixado o Docker, e ela não, ter agora outra imagem ou ter mudado o navegador.
func (s *Service) CheckReserve(ctx context.Context, sb Sandbox) error {
	bp, err := s.blueprints.ByID(ctx, sb.Blueprint)
	if err != nil {
		return err
	}
	if bp.Proof.Digest != sb.ImageDigest {
		return fmt.Errorf("%w: a reserva é de uma imagem anterior do blueprint", ErrInvalidInput)
	}
	if bp.Browser != sb.Browser {
		return fmt.Errorf("%w: a reserva é de antes de o blueprint ligar ou desligar o navegador", ErrInvalidInput)
	}
	bp.Docker = sb.Docker != nil && *sb.Docker
	return s.checkBlueprint(ctx, sb.TeamID, bp, "")
}

// recordDocker cria um ambiente e guarda se ele tem Docker. Na dúvida, fica que não
// tem: só o que se sabe que tinha é refeito com ele contra a regra.
func (s *Service) recordDocker(ctx context.Context, spec provider.Spec, create func() (string, error)) (string, error) {
	if !spec.Docker {
		if err := s.store.SetSandboxDocker(ctx, spec.SandboxID, false); err != nil {
			return "", fmt.Errorf("guardando se a sandbox tem Docker: %w", err)
		}
	}
	ref, err := create()
	if spec.Docker && (err == nil || ref != "") {
		if err := s.store.SetSandboxDocker(ctx, spec.SandboxID, true); err != nil {
			s.log.WarnContext(ctx, "não foi possível guardar que a sandbox tem Docker", "sandbox", spec.SandboxID, "erro", err)
		}
	}
	return ref, err
}

// DockerUse é quantas sandboxes têm Docker, e continuam com ele se a regra o proibir.
type DockerUse struct {
	Sandboxes int `json:"sandboxes"`
}

// DockerInUse conta as sandboxes com Docker da instalação ou, com teamID, do time.
// Nas de antes de isso ser guardado, vale o blueprint de agora.
func (s *Service) DockerInUse(ctx context.Context, user User, teamID string) (DockerUse, error) {
	if err := Authorize(user, ManageOrganization, OrgWide); err != nil {
		return DockerUse{}, err
	}
	sandboxes, err := s.store.ListSandboxes(ctx, Everything)
	if err != nil {
		return DockerUse{}, err
	}
	var use DockerUse
	for _, sb := range sandboxes {
		if teamID != "" && sb.TeamID != teamID || sb.Pool != "" || sb.State == StateDeleting {
			continue
		}
		has := sb.Docker != nil && *sb.Docker
		if sb.Docker == nil {
			bp, err := s.blueprints.ByID(ctx, sb.Blueprint)
			if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrInvalidInput) {
				return DockerUse{}, err
			}
			has = bp.Docker
		}
		if has {
			use.Sandboxes++
		}
	}
	return use, nil
}

// PreviewOffError recusa o preview onde as regras o desligam.
type PreviewOffError struct{ Origin PolicyOrigin }

func (e *PreviewOffError) Error() string {
	return e.Origin.who() + " não deixa abrir no navegador as portas das sandboxes"
}

// AllowPreview diz se as regras deixam abrir as portas da sandbox.
func (s *Service) AllowPreview(ctx context.Context, sb Sandbox) error {
	p, err := s.PolicyFor(ctx, sb.TeamID)
	if err != nil {
		return err
	}
	if preview := p.Sandbox.Preview; !preview.Value {
		return &PreviewOffError{preview.Origin}
	}
	return nil
}

// CheckPreview confere, a cada pedido de preview, que a sandbox ainda é da pessoa,
// está ligada e pode ser aberta.
func (s *Service) CheckPreview(ctx context.Context, userID, sandboxID string) error {
	sb, err := s.GetAs(ctx, userID, PreviewSandbox, sandboxID)
	if err != nil {
		return err
	}
	if sb.State != StateRunning {
		return fmt.Errorf("%w: a sandbox está %s", ErrConflict, sb.State)
	}
	return s.AllowPreview(ctx, sb)
}
