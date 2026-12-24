package controlplane

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"remote-agents/internal/controlplane/provider"
	"remote-agents/internal/ids"
)

const (
	// repoBaseAge é quando vale trocar a base: até lá, buscar só os commits novos
	// é barato.
	repoBaseAge = 3 * 24 * time.Hour
	// repoBaseUnused é quanto uma base sem uso continua guardada.
	repoBaseUnused = 14 * 24 * time.Hour
	// repoBaseGrace dá tempo a uma sandbox que ainda copia a base anterior.
	repoBaseGrace = time.Hour
)

// RepoBase é o workspace de um repositório como ficou logo depois do clone e da
// preparação do blueprint, antes de qualquer sessão.
type RepoBase struct {
	Volume      string
	OwnerID     string
	Repo        string
	BlueprintID string
	CreatedAt   time.Time
	UsedAt      time.Time
	// TeamConnectionID é a conta do time que leu o repositório; vazio, foi a da
	// pessoa. Só serve a quem usa a mesma: quem sai do time perde a cópia.
	TeamConnectionID string
}

// repoBaseKey separa também as portas: são servidores diferentes nas listas de
// repositórios, e a cópia de um não pode servir ao outro.
func repoBaseKey(repoURL string) string { return strings.ToLower(RepoName(repoURL)) }

func (b RepoBase) serves(o RepoBase) bool {
	return b.OwnerID == o.OwnerID && b.Repo == o.Repo && b.BlueprintID == o.BlueprintID && b.TeamConnectionID == o.TeamConnectionID
}

// wantsRepoBase: sem cópia instantânea, a base gastaria o disco que se quer
// poupar; e um blueprint salvo já traz o repositório. Uma parte de uma tarefa
// dividida fica de fora, para receber e para dar: a cópia guarda também os commits
// de branches que ela não pode ver.
func (s *Service) wantsRepoBase(sb Sandbox, bp Blueprint) bool {
	if _, part := sb.Part(); part {
		return false
	}
	return !sb.Locked() && sb.RepoURL != "" && bp.TemplateVolume == "" && s.prov.InstantCopy()
}

// repoBase acha a base mais nova que serve à sandbox.
func (s *Service) repoBase(ctx context.Context, sb Sandbox) (RepoBase, bool) {
	all, err := s.store.ListRepoBases(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "bases de repositório indisponíveis", "erro", err)
		return RepoBase{}, false
	}
	teamAccount, err := s.teamAccountOf(ctx, sb)
	if err != nil {
		return RepoBase{}, false
	}
	want := RepoBase{OwnerID: sb.OwnerID, Repo: repoBaseKey(sb.RepoURL), BlueprintID: sb.Blueprint, TeamConnectionID: teamAccount}
	for _, b := range all { // da mais nova para a mais antiga
		if b.serves(want) {
			b.UsedAt = s.now().UTC()
			if err := s.store.SaveRepoBase(ctx, b); err != nil {
				s.log.WarnContext(ctx, "uso da base não registrado", "volume", b.Volume, "erro", err)
			}
			return b, true
		}
	}
	return RepoBase{}, false
}

// teamAccountOf é a conta de time com que a sandbox lê o repositório; vazio, é a
// da pessoa ou nenhuma. A do time está sempre gravada na sandbox. O erro é de uma
// conta que não vale mais.
func (s *Service) teamAccountOf(ctx context.Context, sb Sandbox) (string, error) {
	if sb.ConnectionID == "" {
		return "", nil
	}
	c, err := s.accounts.Connection(ctx, sb.RepoUse())
	if err != nil || c.TeamID == "" {
		return "", err
	}
	return c.ID, nil
}

// sameReader confere se a conta que lê o repositório ainda é a que se viu em sb: o
// que é copiado do workspace leva a marca do time dela.
func (s *Service) sameReader(ctx context.Context, sb Sandbox) error {
	now, err := s.store.GetSandbox(ctx, sb.ID)
	if err == nil && (now.ConnectionID != sb.ConnectionID || now.AccountTeam != sb.AccountTeam) {
		err = fmt.Errorf("%w: a conta de código da sandbox mudou enquanto o workspace era copiado; tente de novo", ErrConflict)
	}
	return err
}

// saveRepoBase guarda o workspace da sandbox recém-criada. O agentd só se
// conecta depois de clonar e preparar, então é isso que se espera. Se uma sessão
// começar no meio, a próxima sandbox desfaz o que veio a mais.
func (s *Service) saveRepoBase(ctx context.Context, sb Sandbox) {
	if !s.waitConnected(ctx, sb.ID) || s.accounts.CheckRepo(ctx, sb.RepoUse()) != nil {
		return
	}
	teamAccount, err := s.teamAccountOf(ctx, sb)
	if err != nil {
		return
	}
	if s.sameReader(ctx, sb) != nil {
		return
	}
	now := s.now().UTC()
	base := RepoBase{Volume: ids.New("ra-base-"), OwnerID: sb.OwnerID, Repo: repoBaseKey(sb.RepoURL), BlueprintID: sb.Blueprint, CreatedAt: now, UsedAt: now, TeamConnectionID: teamAccount}
	err = s.prov.SnapshotVolume(ctx, s.cfg.SandboxImage, WorkspaceVolume(sb.ID), base.Volume)
	if errors.Is(err, provider.ErrCredentialsFound) {
		s.log.InfoContext(ctx, "repositório com credenciais: sem base para as próximas sandboxes", "sandbox", sb.ID)
		return
	}
	if err == nil {
		// De novo: a conta pode ter mudado durante a cópia.
		if err = s.sameReader(ctx, sb); err == nil {
			err = s.store.SaveRepoBase(ctx, base)
		}
		if err != nil {
			DropVolume(ctx, s.prov, s.log, base.Volume)
		}
	}
	if err != nil {
		s.log.WarnContext(ctx, "base do repositório não guardada", "sandbox", sb.ID, "erro", err)
	}
}

// waitConnected espera a sandbox se conectar ao Relay.
func (s *Service) waitConnected(ctx context.Context, id string) bool {
	ticker := time.NewTicker(s.cfg.LivePoll)
	defer ticker.Stop()
	for {
		if _, connected, _ := s.Live(ctx, id); connected {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
}

// DropVolume apaga um volume que não serve mais; uma falha só é registrada.
func DropVolume(ctx context.Context, prov provider.Provider, log *slog.Logger, volume string) {
	if volume == "" { // cópia de um blueprint sem workspace
		return
	}
	err := prov.DeleteVolume(context.WithoutCancel(ctx), volume)
	if err != nil && !errors.Is(err, provider.ErrNotFound) {
		log.WarnContext(ctx, "volume não removido", "volume", volume, "erro", err)
	}
}

// PruneRepoBases apaga as bases substituídas, as que ninguém usa mais e as de
// repositórios que a organização ou todas as contas da pessoa recusam. A recusa
// de um time não apaga: a base é da pessoa, e serve também fora dele.
func (s *Service) PruneRepoBases(ctx context.Context) error {
	all, err := s.store.ListRepoBases(ctx)
	if err != nil {
		return err
	}
	now := s.now()
	var newest []RepoBase
	var errs []error
	for _, b := range all {
		replaced := false
		for _, n := range newest {
			replaced = replaced || n.serves(b) && now.Sub(n.CreatedAt) > repoBaseGrace
		}
		if !replaced && now.Sub(b.UsedAt) < repoBaseUnused && !s.refusedBase(ctx, b, now) {
			newest = append(newest, b)
			continue
		}
		if err := s.store.DeleteRepoBase(ctx, b.Volume); err != nil {
			errs = append(errs, err)
			continue
		}
		DropVolume(ctx, s.prov, s.log, b.Volume)
	}
	return errors.Join(errs...)
}

// refusedBase diz se o repositório da base saiu das listas. A usada há pouco
// fica até a próxima limpeza: uma sandbox pode estar copiando dela.
func (s *Service) refusedBase(ctx context.Context, b RepoBase, now time.Time) bool {
	if now.Sub(b.UsedAt) <= repoBaseGrace {
		return false
	}
	use := RepoUse{OwnerID: b.OwnerID, RepoURL: "https://" + b.Repo}
	if b.TeamConnectionID == "" {
		return RepoDenied(s.accounts.CheckRepo(ctx, use))
	}
	c, err := s.store.GetConnection(ctx, b.TeamConnectionID)
	if errors.Is(err, ErrNotFound) {
		return true
	}
	if err != nil {
		return false
	}
	// Quem saiu do time também perde a cópia: a conta some para ele.
	use.TeamID, use.ConnectionID = c.TeamID, c.ID
	_, err = s.accounts.Connection(ctx, use)
	var missing *AccountMissingError
	return RepoDenied(err) || errors.As(err, &missing)
}
