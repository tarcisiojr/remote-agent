package blueprints

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/ids"
)

// SaveRequest transforma o workspace de uma sandbox em blueprint.
type SaveRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// TeamID restringe o blueprint ao time; vazio, toda a organização o usa, a
	// não ser que o workspace tenha vindo de um time: então fica nele ou, se a
	// pessoa não é mais dele, só com ela.
	TeamID string `json:"teamId"`
	// Context são instruções extras; só chegam por uma proposta aprovada.
	Context string `json:"-"`
	// Setup substitui o script de preparação; vazio mantém o de origem.
	Setup string `json:"-"`
	// privateRepo marca o que o agente criou sozinho: só do dono e deste repositório.
	privateRepo string
	// sandboxTeam põe o blueprint no time da sandbox, se ela for de um.
	sandboxTeam bool
}

const (
	maxBlueprintName        = 60
	maxBlueprintDescription = 300
)

// TemplateVolume é o volume com o workspace de um blueprint salvo.
func TemplateVolume(blueprintID string) string { return "ra-tpl-" + blueprintID }

// copyTeam é o time em que fica a cópia de um workspace que veio de origin. Se a
// pessoa saiu dele, ou se ele acabou, a cópia fica só com ela.
func copyTeam(user cp.User, origin string) string {
	if cp.CheckShare(user, origin) != nil {
		return ""
	}
	return origin
}

// Save copia o workspace da sandbox para um blueprint novo, visível a todos ou
// só a um time. Nunca fica mais aberto do que a origem do workspace. Agente,
// imagem, memória e contexto vêm do blueprint da sandbox; a home do usuário
// (login do Claude Code) nunca entra na cópia.
func (s *Service) Save(ctx context.Context, user cp.User, sandboxID string, req SaveRequest) (cp.Blueprint, error) {
	name, desc := strings.TrimSpace(req.Name), strings.TrimSpace(req.Description)
	if err := validateBlueprintText(name, desc, req.Context, req.Setup); err != nil {
		return cp.Blueprint{}, err
	}
	sb, err := s.sandboxes.Get(ctx, user, cp.OpenSandbox, sandboxID)
	if err != nil {
		return cp.Blueprint{}, err
	}
	if sb.State != cp.StateRunning && sb.State != cp.StateSuspended {
		return cp.Blueprint{}, fmt.Errorf("%w: a sandbox precisa estar rodando ou suspensa", cp.ErrConflict)
	}
	base, err := s.ByID(ctx, sb.Blueprint)
	if err != nil {
		return cp.Blueprint{}, err
	}
	if err := req.keepInTeam(user, sb); err != nil {
		return cp.Blueprint{}, err
	}
	if err := s.checkCopy(ctx, user, sb, req.TeamID); err != nil {
		return cp.Blueprint{}, err
	}
	bp := base
	bp.Version = 0
	bp.ID, bp.Name, bp.Description = ids.New("snap-"), name, desc
	bp.Context = cp.JoinContext(base.Context, req.Context)
	if req.Setup != "" {
		bp.Setup = req.Setup
	}
	bp.Source, bp.CreatedBy = cp.BlueprintSnapshot, user.ID
	bp.TeamID, bp.OriginTeam, bp.Repo = req.TeamID, cmp.Or(sb.OriginTeam, req.TeamID), req.privateRepo
	bp.AccountTeam = sb.AccountTeam
	bp.Private = bp.OriginTeam != "" || bp.Repo != ""
	bp.TemplateVolume, bp.CreatedAt = TemplateVolume(bp.ID), s.now().UTC()
	// Sem imagem própria, ele parte da imagem da plataforma de cada momento, como o de
	// origem.
	if err := s.reuse(ctx, base, &bp); err != nil {
		return cp.Blueprint{}, err
	}

	err = s.prov.SnapshotVolume(ctx, s.cfg.SandboxImage, cp.WorkspaceVolume(sb.ID), bp.TemplateVolume)
	if errors.Is(err, provider.ErrCredentialsFound) {
		return cp.Blueprint{}, fmt.Errorf("%w: o workspace tem credenciais (chaves, .netrc, .env ou .npmrc com tokens, ou um token na configuração do git); "+
			"remova-as e use as variáveis de ambiente das Configurações", cp.ErrInvalidInput)
	}
	if errors.Is(err, provider.ErrNoSpace) {
		return cp.Blueprint{}, fmt.Errorf("%w: %w; apague blueprints ou sandboxes sem uso, ou peça mais disco a quem administra a plataforma", cp.ErrConflict, err)
	}
	if errors.Is(err, provider.ErrVolumeMissing) {
		return cp.Blueprint{}, fmt.Errorf("%w: o workspace desta sandbox não existe mais, e não há o que salvar", cp.ErrConflict)
	}
	if err != nil {
		return cp.Blueprint{}, fmt.Errorf("copiando o workspace: %w", err)
	}
	// A conta pode ter sido trocada pela de um time durante a cópia.
	now, err := s.sandboxes.Get(ctx, user, cp.OpenSandbox, sandboxID)
	if err == nil && now.AccountTeam != sb.AccountTeam {
		err = fmt.Errorf("%w: a conta de código da sandbox mudou durante a cópia; tente de novo", cp.ErrConflict)
	}
	if err == nil { // depois da cópia, que demora: a lista pode ter sido apertada
		bp.Network, err = s.sandboxes.Network().CopyList(ctx, base.ID, now.NetworkLimit)
	}
	if err == nil {
		err = s.createCopy(ctx, bp)
	}
	if err != nil {
		cp.DropVolume(ctx, s.prov, s.log, bp.TemplateVolume)
		return cp.Blueprint{}, err
	}
	s.sandboxes.Audit(ctx, user, "blueprint.create", bp.ID, "sandbox="+sb.ID)
	return bp, nil
}

// checkCopy confere se o workspace ainda pode virar blueprint: a pessoa é do time
// cuja conta o leu, e o repositório está liberado para a sandbox e para o time que
// vai receber a cópia.
func (s *Service) checkCopy(ctx context.Context, user cp.User, sb cp.Sandbox, teamID string) error {
	if cp.CheckShare(user, sb.AccountTeam) != nil {
		return fmt.Errorf("%w: o conteúdo desta sandbox foi lido com a conta de código de um time de que você não faz parte, e não pode virar blueprint", cp.ErrInvalidInput)
	}
	use := sb.RepoUse()
	err := s.sandboxes.Accounts().CheckRepo(ctx, use)
	if err == nil && teamID != "" && teamID != sb.TeamID {
		use.TeamID = teamID
		err = s.sandboxes.Accounts().CheckRepo(ctx, use)
	}
	return err
}

// keepInTeam resolve o time do blueprint novo e recusa levar o workspace para
// fora do time de onde ele veio.
func (r *SaveRequest) keepInTeam(user cp.User, sb cp.Sandbox) error {
	if r.privateRepo != "" {
		return nil // só do dono; a origem fica guardada para as cópias
	}
	switch {
	case sb.OriginTeam == "":
		if r.sandboxTeam {
			r.TeamID = sb.TeamID
		}
	case r.TeamID != "" && r.TeamID != sb.OriginTeam:
		return fmt.Errorf("%w: o conteúdo desta sandbox é de um time, e a cópia só pode ficar nele", cp.ErrInvalidInput)
	case r.TeamID == "":
		r.TeamID = copyTeam(user, sb.OriginTeam)
	}
	return cp.CheckShare(user, r.TeamID)
}

// Delete remove um blueprint salvo (quem criou, um admin ou um maintainer do time). É
// recusado enquanto houver sandboxes ou gatilhos que dependam dele.
func (s *Service) Delete(ctx context.Context, user cp.User, id string) error {
	saved, err := s.store.ListBlueprints(ctx)
	if err != nil {
		return err
	}
	var bp *cp.Blueprint
	for i := range saved {
		if saved[i].ID == id {
			bp = &saved[i]
		}
	}
	if bp == nil {
		return cp.ErrNotFound
	}
	if err := cp.Authorize(user, cp.DeleteBlueprint, bp.Resource()); err != nil {
		return err
	}
	sandboxes, err := s.store.ListSandboxes(ctx, cp.Everything)
	if err != nil {
		return err
	}
	for _, sb := range sandboxes {
		if sb.Blueprint == id && !sb.Trial() { // a de teste sai sozinha
			return fmt.Errorf("%w: há sandboxes criadas a partir deste blueprint", cp.ErrConflict)
		}
	}
	triggers, err := s.store.ListTriggers(ctx, cp.Everything)
	if err != nil {
		return err
	}
	for _, t := range triggers {
		if t.Blueprint == id {
			return fmt.Errorf("%w: há gatilhos que usam este blueprint", cp.ErrConflict)
		}
	}
	if err := s.store.DeleteBlueprint(ctx, id); err != nil {
		return err
	}
	s.wake() // a sandbox de teste dele, se há uma, sai na próxima passada
	if err := s.dropVersions(ctx, id); err != nil {
		s.log.WarnContext(ctx, "versões do blueprint não removidas", "blueprint", id, "erro", err)
	}
	if bp.TemplateVolume != "" { // se uma atualização o trocou agora, o novo sai como sobra
		s.dropWorkspace(ctx, bp.TemplateVolume)
	}
	s.sandboxes.Audit(ctx, user, "blueprint.delete", id, bp.Name)
	return nil
}
