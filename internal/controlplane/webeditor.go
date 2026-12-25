package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"remote-agents/internal/controlplane/imagesign"
	"remote-agents/internal/controlplane/provider"
)

// Este arquivo diz quem pode abrir o editor no navegador e com o quê (ADR 0068). Quem o abre,
// acompanha e encerra é o pacote webeditor.

// WebEditorPrefix começa o id de todo editor no navegador.
const WebEditorPrefix = "wed-"

// Prazo de cada editor, em segundos, e a memória dele.
const (
	defaultWebEditorSeconds = 8 * 3600
	MinWebEditorSeconds     = 15 * 60
	MaxWebEditorSeconds     = 12 * 3600

	defaultWebEditorMemoryMB = 2048
	MinWebEditorMemoryMB     = 1024
	MaxWebEditorMemoryMB     = 16384

	webEditorCPUs = 2
)

func (r SandboxRules) checkWebEditor() error {
	if s := r.WebEditorSeconds; s != nil && (*s < MinWebEditorSeconds || *s > MaxWebEditorSeconds) {
		return fmt.Errorf("%w: o editor no navegador vale de 15 minutos a 12 horas", ErrInvalidInput)
	}
	if m := r.WebEditorMemoryMB; m != nil && (*m < MinWebEditorMemoryMB || *m > MaxWebEditorMemoryMB) {
		return fmt.Errorf("%w: a memória do editor no navegador vai de 1 a 16 GB", ErrInvalidInput)
	}
	return nil
}

// WebEditorOffError recusa o editor no navegador onde as regras o desligam.
type WebEditorOffError struct{ Origin PolicyOrigin }

func (e *WebEditorOffError) Error() string {
	return e.Origin.who() + " não deixa abrir o editor no navegador"
}

func (e *WebEditorOffError) Unwrap() error { return ErrForbidden }

// WebEditorEndedError é o editor que já foi encerrado, com o motivo.
type WebEditorEndedError struct{ Why string }

func (e *WebEditorEndedError) Error() string {
	return "o editor foi encerrado: " + e.Why
}

func (e *WebEditorEndedError) Unwrap() error { return ErrNotFound }

// ErrNoWebEditor recusa o editor na instalação que não o oferece.
var ErrNoWebEditor = fmt.Errorf("%w: esta instalação não oferece o editor no navegador", ErrConflict)

// O que falta para a instalação oferecer o editor no navegador.
const (
	WebEditorNeedsDomain = "domain" // o endereço de preview
	WebEditorNeedsImage  = "image"
)

// WebEditorMissing diz o que falta à instalação; vazio, ela o oferece.
func (s *Service) WebEditorMissing() string {
	switch {
	case !s.cfg.Preview:
		return WebEditorNeedsDomain
	case s.cfg.WebEditorImage == "":
		return WebEditorNeedsImage
	}
	return ""
}

// WebEditorTerms é o que vale para um editor na sandbox agora.
type WebEditorTerms struct {
	// TeamID é o time da sandbox: o editor não a segue para outro.
	TeamID string
	Lasts  time.Duration
}

// CheckWebEditor confere que a pessoa pode ter um editor no navegador na sandbox agora.
func (s *Service) CheckWebEditor(ctx context.Context, userID, sandboxID string) (WebEditorTerms, error) {
	_, _, terms, err := s.webEditorTerms(ctx, userID, sandboxID)
	return terms, err
}

func (s *Service) webEditorTerms(ctx context.Context, userID, sandboxID string) (Sandbox, Policy, WebEditorTerms, error) {
	sb, err := s.GetAs(ctx, userID, UseWebEditor, sandboxID)
	if err != nil {
		return sb, Policy{}, WebEditorTerms{}, err
	}
	p, err := s.PolicyFor(ctx, sb.TeamID)
	switch {
	case err != nil:
	case !p.Sandbox.WebEditor.Value:
		err = &WebEditorOffError{p.Sandbox.WebEditor.Origin}
	case s.WebEditorMissing() != "":
		err = ErrNoWebEditor
	case sb.State != StateRunning:
		err = fmt.Errorf("%w: a sandbox não está ligada", ErrConflict)
	}
	return sb, p, WebEditorTerms{sb.TeamID, time.Duration(p.Sandbox.WebEditorSeconds.Value) * time.Second}, err
}

// WebEditorSpec descreve o ambiente do editor id na sandbox da pessoa. Vai o workspace, a rede
// da sandbox, o nome de quem assina os commits e o endereço do repositório; nada de login,
// segredo, variável da pessoa ou credencial da conta de código. Quem chama põe o token do Relay.
func (s *Service) WebEditorSpec(ctx context.Context, userID, sandboxID, id string) (provider.WebEditorSpec, error) {
	sb, p, terms, err := s.webEditorTerms(ctx, userID, sandboxID)
	if err == nil {
		err = s.CheckTeamBudget(ctx, sb.TeamID)
	}
	if err != nil {
		return provider.WebEditorSpec{}, err
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err != nil {
		return provider.WebEditorSpec{}, err
	}
	image, err := s.images.Resolve(ctx, WebEditorImageUse(s.cfg.WebEditorImage), p.Rules)
	if err != nil {
		return provider.WebEditorSpec{}, err
	}
	host, err := s.gitHost(ctx, sb)
	if err != nil {
		return provider.WebEditorSpec{}, err
	}
	env := s.networkEnv()
	if host != "" {
		env[gitHostEnv], env["AGENTD_REPO_URL"] = host, sb.RepoURL
	}
	for name, value := range map[string]string{
		"AGENTD_RELAY_URL": s.cfg.AgentRelayURL, "AGENTD_RELAY_CA": s.cfg.RelayCA, "AGENTD_SANDBOX_ID": id, "AGENTD_WORKDIR": s.cfg.WorkspaceMount,
		"AGENTD_GIT_NAME": owner.Name, "AGENTD_GIT_EMAIL": owner.Email, "AGENTD_EDITOR_SECONDS": strconv.Itoa(int(terms.Lasts.Seconds())),
	} {
		env[name] = value
	}
	return provider.WebEditorSpec{
		ID: id, SandboxID: sb.ID, OwnerID: sb.OwnerID, Image: image, Env: env,
		WorkspaceVolume: WorkspaceVolume(sb.ID), WorkspaceMount: s.cfg.WorkspaceMount, Network: s.cfg.Network,
		MemoryMB: int(p.Sandbox.WebEditorMemoryMB.Value), CPUs: webEditorCPUs, Lasts: terms.Lasts,
	}, nil
}

// ReserveWebEditor soma ao uso da sandbox o que o editor dela reserva; zero é sem editor. A
// sandbox que não existe mais não reserva nada.
func (s *Service) ReserveWebEditor(ctx context.Context, sandboxID string, cpus, memoryMB int) error {
	if err := s.store.SetWebEditorResources(ctx, sandboxID, cpus, memoryMB); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	return nil
}

// WebEditorImageID identifica a imagem do editor entre as da plataforma.
const WebEditorImageID = "web-editor"

// WebEditorImageUse é a imagem do editor no navegador, que vem da instalação como a do
// navegador do agente.
func WebEditorImageUse(image string) ImageUse {
	return ImageUse{Kind: imagesign.KindAgent, ID: WebEditorImageID, Image: image, Platform: true}
}

// WebEditorActivity é o uso do editor no navegador de uma sandbox.
type WebEditorActivity struct {
	// Open diz que há um aberto agora.
	Open bool
	// SeenAt é a última vez em que alguém o usou, também depois de encerrado.
	SeenAt time.Time
	// Guessed diz que SeenAt é só quando a plataforma subiu: de antes disso ela não sabe.
	Guessed bool
}

// WebEditors são os editores, para quem liga e desliga as sandboxes.
type WebEditors interface {
	Activity(sandboxID string) WebEditorActivity
	// Stop encerra o editor da sandbox e só volta com o workspace solto.
	Stop(ctx context.Context, sandboxID, why string) error
}

type noWebEditors struct{}

func (noWebEditors) Activity(string) WebEditorActivity          { return WebEditorActivity{} }
func (noWebEditors) Stop(context.Context, string, string) error { return nil }

// UseWebEditors liga os editores no navegador ao ciclo de vida. Chame antes de atender.
func (s *Service) UseWebEditors(w WebEditors) { s.webEditors = w }

// webEditorInUse é por quanto tempo depois da última conferência ainda há alguém no editor: a
// conexão aberta é conferida a cada 30 segundos.
const webEditorInUse = time.Minute

// closeWebEditor tira o editor antes do ambiente da sandbox. Se ele não sai, a faxina do pacote
// webeditor tenta de novo.
func (s *Service) closeWebEditor(ctx context.Context, sandboxID, why string) error {
	err := s.webEditors.Stop(ctx, sandboxID, why)
	if err != nil {
		err = fmt.Errorf("encerrando o editor no navegador: %w", err)
		s.log.WarnContext(ctx, "o editor no navegador ainda não saiu", "sandbox", sandboxID, "erro", err)
	}
	return err
}

// WebEditorUse é quantos editores no navegador estão abertos, e acabam se a regra os proibir.
type WebEditorUse struct {
	Editors int `json:"editors"`
	// Missing é o que falta à instalação para oferecê-los: "domain" ou "image".
	Missing string `json:"missing,omitempty"`
}

// WebEditorsInUse conta os abertos na instalação ou, com teamID, no time.
func (s *Service) WebEditorsInUse(ctx context.Context, user User, teamID string) (WebEditorUse, error) {
	if err := Authorize(user, ManageOrganization, OrgWide); err != nil {
		return WebEditorUse{}, err
	}
	reach := Everything
	if teamID != "" {
		reach = sharedWith(teamID)
	}
	list, err := s.store.ListSandboxes(ctx, reach)
	if err != nil {
		return WebEditorUse{}, err
	}
	use := WebEditorUse{Missing: s.WebEditorMissing()}
	for _, sb := range list {
		if s.webEditors.Activity(sb.ID).Open {
			use.Editors++
		}
	}
	return use, nil
}

// withWebEditor soma o que o editor reserva ao que a sandbox reserva. Sem saber o dela, o total
// continua desconhecido.
func (sb Sandbox) withWebEditor() (cpus, memoryMB int) {
	if cmp.Or(sb.CPUs, sb.MemoryMB) == 0 {
		return 0, 0
	}
	return sb.CPUs + sb.WebEditorCPUs, sb.MemoryMB + sb.WebEditorMemoryMB
}
