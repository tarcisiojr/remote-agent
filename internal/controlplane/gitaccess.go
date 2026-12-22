package controlplane

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// ErrSecretsUnavailable indica que o cofre de segredos não respondeu.
var ErrSecretsUnavailable = errors.New("cofre de segredos indisponível")

// AccountMissingError indica que falta conectar a conta do servidor de um
// repositório. Provider é vazio quando não se sabe qual é o servidor.
type AccountMissingError struct{ Provider, message string }

func (e *AccountMissingError) Error() string { return e.message }

// SCMError é a recusa de um servidor de código a uma operação.
type SCMError struct {
	Provider string
	Err      error
}

func (e *SCMError) Error() string { return e.Err.Error() }
func (e *SCMError) Unwrap() error { return e.Err }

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
	if err == nil {
		err = CheckOperator(owner)
	}
	if err != nil {
		return GitAccess{}, err
	}
	p, cred, ok, err := s.repoAccount(ctx, owner.ID, sb.RepoURL)
	if err != nil {
		return GitAccess{}, err
	}
	if !ok {
		return GitAccess{}, fmt.Errorf("%w: nenhuma conta conectada é do servidor deste repositório", ErrNotFound)
	}
	return GitAccess{SandboxID: sb.ID, Owner: owner, RepoURL: sb.RepoURL, BaseURL: cred.BaseURL, Username: p.GitUser, Token: cred.Token}, nil
}

// repoAccount acha a conta da pessoa que fica no mesmo host do repositório. É o
// único lugar que decide qual credencial um repositório recebe.
func (s *Service) repoAccount(ctx context.Context, userID, repoURL string) (scm.Provider, GitCredential, bool, error) {
	if s.secrets == nil || repoURL == "" {
		return scm.Provider{}, GitCredential{}, false, nil
	}
	for _, p := range s.cfg.SCM {
		cred, _, ok, err := s.secrets.Account(ctx, p.ID, userID)
		if err != nil {
			return scm.Provider{}, GitCredential{}, false, fmt.Errorf("%w: lendo a credencial do %s: %w", ErrSecretsUnavailable, p.Name, err)
		}
		if ok && scm.SameHost(repoURL, cred.BaseURL) {
			return p, cred, true, nil
		}
	}
	return scm.Provider{}, GitCredential{}, false, nil
}

// accountMissing diz qual conta falta conectar para o repositório.
func (s *Service) accountMissing(repoURL string) error {
	var names []string
	for _, p := range s.cfg.SCM {
		if p.Hosts(repoURL) {
			return &AccountMissingError{p.ID, "conecte sua conta do " + p.Name + " em Configurações"}
		}
		names = append(names, p.Name)
	}
	host := repoURL
	if u, err := url.Parse(repoURL); err == nil {
		host = u.Host
	}
	return &AccountMissingError{message: "nenhuma conta conectada é de " + host + "; conecte o " + strings.Join(names, " ou o ") + " desse endereço em Configurações"}
}

// OpenMergeRequest abre, com a conta da pessoa, um MR ou PR no repositório da
// sandbox e o liga a ela. Nasce como rascunho.
func (s *Service) OpenMergeRequest(ctx context.Context, user User, sb Sandbox, req scm.MergeRequest) (scm.CreatedMR, error) {
	if req.SourceBranch == "" || req.TargetBranch == "" || strings.TrimSpace(req.Title) == "" {
		return scm.CreatedMR{}, fmt.Errorf("%w: informe branch de origem, branch de destino e título", ErrInvalidInput)
	}
	if sb.RepoURL == "" {
		return scm.CreatedMR{}, fmt.Errorf("%w: a sandbox não tem repositório", ErrInvalidInput)
	}
	p, cred, ok, err := s.repoAccount(ctx, user.ID, sb.RepoURL)
	if err != nil {
		return scm.CreatedMR{}, err
	}
	if !ok {
		return scm.CreatedMR{}, s.accountMissing(sb.RepoURL)
	}
	project, err := scm.ProjectPath(sb.RepoURL, cred.BaseURL)
	if err != nil {
		return scm.CreatedMR{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	mr, err := p.Client.CreateMergeRequest(ctx, cred.BaseURL, cred.Token, project, req)
	if err != nil {
		return scm.CreatedMR{}, &SCMError{p.ID, err}
	}
	s.Audit(ctx, user, p.CreateAction, sb.ID, mr.WebURL)
	link := Link{
		Kind: LinkChange, Source: p.ID, Ref: fmt.Sprintf("%s%d", p.Mark, mr.IID),
		Title: shorten(req.Title, maxLinkTitle), URL: mr.WebURL, State: LinkOpen,
	}
	// O MR já existe: sem o vínculo, só falta mostrá-lo na sessão.
	if err := s.AddLink(ctx, sb.ID, link); err != nil {
		s.log.Warn("não foi possível ligar o MR à sandbox", "sandbox", sb.ID, "erro", err)
	}
	return mr, nil
}

// shorten limita um texto a limit caracteres, numa linha só.
func shorten(text string, limit int) string {
	r := []rune(strings.Join(strings.Fields(text), " "))
	return string(r[:min(len(r), limit)])
}
