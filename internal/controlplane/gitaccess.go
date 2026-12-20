package controlplane

import (
	"context"
	"fmt"

	"remote-agents/internal/controlplane/scm"
)

// GitAccess é a credencial que o control plane usa no git de uma sandbox.
type GitAccess struct {
	SandboxID string
	Owner     User
	RepoURL   string
	BaseURL   string // servidor da conta conectada
	Username  string
	Token     string
}

// AgentGit acha a credencial do repositório da sandbox. Ela fica no control
// plane. Vale também antes de a sandbox rodar, por causa do primeiro clone.
func (s *Service) AgentGit(ctx context.Context, sandboxID string) (GitAccess, error) {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return GitAccess{}, err
	}
	if sb.State == StateSuspended {
		return GitAccess{}, fmt.Errorf("%w: a sandbox está suspensa", ErrConflict)
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err != nil {
		return GitAccess{}, err
	}
	cred, username, ok, err := s.gitCredential(ctx, owner.ID, sb.RepoURL)
	if err != nil {
		return GitAccess{}, err
	}
	if !ok {
		return GitAccess{}, fmt.Errorf("%w: nenhuma conta conectada é do servidor deste repositório", ErrNotFound)
	}
	return GitAccess{SandboxID: sb.ID, Owner: owner, RepoURL: sb.RepoURL, BaseURL: cred.BaseURL, Username: username, Token: cred.Token}, nil
}

// gitCredential devolve a conta que fica no mesmo host do repositório e o
// usuário que o servidor espera junto do token.
func (s *Service) gitCredential(ctx context.Context, userID, repoURL string) (GitCredential, string, bool, error) {
	if s.secrets == nil || repoURL == "" {
		return GitCredential{}, "", false, nil
	}
	for _, p := range []struct{ id, name, gitUser string }{{ProviderGitLab, "GitLab", "oauth2"}, {ProviderGitHub, "GitHub", "x-access-token"}} {
		cred, _, ok, err := s.secrets.Account(ctx, p.id, userID)
		if err != nil {
			return GitCredential{}, "", false, fmt.Errorf("lendo a credencial do %s: %w", p.name, err)
		}
		if ok && scm.SameHost(repoURL, cred.BaseURL) {
			return cred, p.gitUser, true, nil
		}
	}
	return GitCredential{}, "", false, nil
}
