package controlplane

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"remote-agents/internal/controlplane/authorship"
	"remote-agents/internal/controlplane/scm"
)

// ErrSecretsUnavailable indica que o cofre de segredos não respondeu.
var ErrSecretsUnavailable = errors.New("cofre de segredos indisponível")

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
	TeamID    string
	Owner     User
	RepoURL   string
	BaseURL   string // servidor da conta conectada
	// Connection é a conta, da pessoa ou do time.
	Connection Connection
	Username   string
	// Token pode ser só a referência de uma conta por App: o git usa o de GitToken.
	Token string
	// ReadOnly recusa o push: as sandboxes de teste e de revisor só leem o repositório.
	ReadOnly bool
	// Task é a tarefa de que a sandbox nasceu; vazio, foi a pessoa que a abriu.
	Task string
	// Editor é o editor no navegador de que veio o pedido; vazio, ele veio da sandbox. As
	// regras são as mesmas: mudam o texto da recusa e o registro.
	Editor EditorGit
}

// EditorGit é um editor no navegador usando o git da sandbox dele.
type EditorGit struct {
	ID       string
	OpenedBy User
}

// openMR diz a quem fez o push como abrir o MR.
func (a GitAccess) openMR() string {
	if a.Editor.ID != "" {
		return "abra o MR na página da sessão"
	}
	return "abra o MR com open_merge_request"
}

// AgentGit acha a credencial do repositório da sandbox. Ela fica no control
// plane. Vale também antes de a sandbox rodar, por causa do primeiro clone.
func (s *Service) AgentGit(ctx context.Context, sandboxID string) (GitAccess, error) {
	sb, err := s.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return GitAccess{}, err
	}
	switch sb.State { // parando, ela ainda envia o WIP
	case StateSuspended:
		return GitAccess{}, fmt.Errorf("%w: a sandbox está suspensa", ErrConflict)
	case StateFailed:
		return GitAccess{}, fmt.Errorf("%w: a sandbox falhou; retome-a", ErrConflict)
	}
	owner, err := s.store.GetUser(ctx, sb.OwnerID)
	if err == nil {
		err = CheckOperator(owner)
	}
	if err != nil {
		return GitAccess{}, err
	}
	p, account, err := s.repoAccount(ctx, sb)
	if NoAccount(err) {
		return GitAccess{}, fmt.Errorf("%w: nenhuma conta conectada é do servidor deste repositório", ErrNotFound)
	}
	if err != nil {
		return GitAccess{}, err
	}
	return GitAccess{SandboxID: sb.ID, TeamID: sb.TeamID, Owner: owner, RepoURL: sb.RepoURL, BaseURL: account.BaseURL, Connection: account.Connection, Username: p.GitUser, Token: account.Token, ReadOnly: sb.Locked(), Task: sb.OriginTask}, nil
}

// GitToken é o token com que o git lê ou publica no repositório da sandbox: o da conta
// ou, numa por App instalado, um só deste repositório e desta operação.
func (s *Service) GitToken(ctx context.Context, access GitAccess, push bool) (string, error) {
	p, project, err := s.gitProject(access)
	if err != nil {
		return "", err
	}
	return p.ResolveGit(ctx, access.Token, project, push)
}

// GitRefused diz por que o servidor negou o git, se o motivo é a instalação do App da conta.
func (s *Service) GitRefused(ctx context.Context, access GitAccess, push bool) error {
	p, project, err := s.gitProject(access)
	if err != nil {
		return err
	}
	return p.GitRefused(ctx, access.Token, project, push)
}

// gitProject são o servidor e o caminho do repositório da sandbox.
func (s *Service) gitProject(access GitAccess) (scm.Provider, string, error) {
	p, ok := s.cfg.SCM.ByID(access.Connection.Provider)
	if !ok {
		return scm.Provider{}, "", fmt.Errorf("%w: servidor %q", ErrNotFound, access.Connection.Provider)
	}
	project, err := scm.ProjectPath(access.RepoURL, access.BaseURL)
	return p, project, err
}

// CheckGitRead diz se o git da sandbox pode ler, sem credencial, outro
// repositório do mesmo servidor. A lista da conta não entra: ela não é usada.
func (s *Service) CheckGitRead(ctx context.Context, access GitAccess, repoURL string) error {
	return s.accounts.CheckShared(ctx, access.TeamID, repoURL)
}

// Accounts é a escolha da conta de código das pessoas.
func (s *Service) Accounts() GitAccounts { return s.accounts }

// UseConnectionTokens troca de onde vêm os tokens das contas de código, antes de
// a plataforma atender: quem os renova é o pacote connections.
func (s *Service) UseConnectionTokens(tokens ConnectionTokens) { s.accounts.tokens = tokens }

// repoAccount é a conta do dono que a sandbox usa no repositório dela.
func (s *Service) repoAccount(ctx context.Context, sb Sandbox) (scm.Provider, GitAccount, error) {
	account, err := s.accounts.SandboxAccount(ctx, sb)
	if err != nil {
		return scm.Provider{}, GitAccount{}, err
	}
	p, ok := s.cfg.SCM.ByID(account.Provider)
	if !ok {
		return scm.Provider{}, GitAccount{}, fmt.Errorf("%w: a instalação não conhece mais o servidor %s", ErrConflict, account.Provider)
	}
	return p, account, nil
}

// SetSandboxConnection troca a conta que a sandbox usa no repositório. O
// agente age com ela: só o dono a escolhe, entre as dele e as do time.
func (s *Service) SetSandboxConnection(ctx context.Context, user User, id, connectionID string) error {
	sb, err := s.Get(ctx, user, ChooseSandboxAccount, id)
	if err != nil {
		return err
	}
	if connectionID == "" || sb.RepoURL == "" {
		return fmt.Errorf("%w: escolha uma conta para uma sandbox com repositório", ErrInvalidInput)
	}
	if sb.State == StateProvisioning {
		return fmt.Errorf("%w: a sandbox ainda está sendo criada com a conta atual; troque quando ela ligar", ErrConflict)
	}
	use := sb.RepoUse()
	use.ConnectionID = connectionID
	c, err := s.accounts.Connection(ctx, use)
	if err != nil || c.ID == sb.ConnectionID {
		return err
	}
	if err := s.store.SetSandboxConnection(ctx, id, sb.ConnectionID, c.ID); err != nil {
		return err
	}
	s.Audit(ctx, user, "sandbox.connection", id, c.Name+" ("+c.ID+")"+TeamAccountNote(c))
	return nil
}

// OpenMergeRequest abre o MR ou PR que a pessoa pediu na interface: o texto é
// dela, e sai como está. Com a conta do time, ganha o nome dela, que no servidor
// não apareceria. O do agente é OpenAgentMergeRequest.
func (s *Service) OpenMergeRequest(ctx context.Context, user User, sb Sandbox, req scm.MergeRequest) (scm.CreatedMR, error) {
	opened, err := s.openMergeRequest(ctx, user, sb, req, "", func(c Connection) string {
		if c.TeamID == "" {
			return req.Description
		}
		return authorship.Compose(req.Description, authorship.RequestedFooter(user.Name), "")
	})
	return opened.CreatedMR, err
}

// openedMR é um MR recém-aberto, com o que falta para mexer nele.
type openedMR struct {
	scm.CreatedMR
	provider scm.Provider
	account  GitAccount
	project  string
}

// openMergeRequest abre, com a conta da pessoa, um MR ou PR no repositório da
// sandbox e o liga a ela. Nasce como rascunho. note vai na auditoria, e describe
// monta a descrição, que depende da conta usada.
func (s *Service) openMergeRequest(ctx context.Context, user User, sb Sandbox, req scm.MergeRequest, note string, describe func(Connection) string) (openedMR, error) {
	if req.SourceBranch == "" || req.TargetBranch == "" || strings.TrimSpace(req.Title) == "" {
		return openedMR{}, fmt.Errorf("%w: informe branch de origem, branch de destino e título", ErrInvalidInput)
	}
	if sb.RepoURL == "" {
		return openedMR{}, fmt.Errorf("%w: a sandbox não tem repositório", ErrInvalidInput)
	}
	p, cred, err := s.repoAccount(ctx, sb)
	if err != nil {
		return openedMR{}, err
	}
	project, err := scm.ProjectPath(sb.RepoURL, cred.BaseURL)
	if err != nil {
		return openedMR{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	req.Description = describe(cred.Connection)
	mr, err := p.Client.CreateMergeRequest(ctx, cred.BaseURL, cred.Token, project, req)
	if err != nil {
		return openedMR{}, &SCMError{p.ID, err}
	}
	s.Audit(ctx, user, p.CreateAction, sb.ID, mr.WebURL+note+TeamAccountNote(cred.Connection))
	s.notePartChange(ctx, sb, req.SourceBranch, mr.WebURL)
	link := Link{
		Kind: LinkChange, Source: p.ID, Ref: fmt.Sprintf("%s%d", p.Mark, mr.IID),
		Title: shorten(req.Title, maxLinkTitle), URL: mr.WebURL, State: LinkOpen,
	}
	// O MR já existe: sem o vínculo, só falta mostrá-lo na sessão.
	if err := s.AddLink(ctx, sb.ID, link); err != nil {
		s.log.WarnContext(ctx, "não foi possível ligar o MR à sandbox", "sandbox", sb.ID, "erro", err)
	}
	return openedMR{mr, p, cred, project}, nil
}

// TeamAccountNote diz, na auditoria, que a conta usada é de um time.
func TeamAccountNote(c Connection) string {
	if c.TeamID == "" {
		return ""
	}
	return fmt.Sprintf(" conta=%s (%s) do time %s", c.Name, c.ID, c.TeamID)
}

// shorten limita um texto a limit caracteres, numa linha só.
func shorten(text string, limit int) string {
	r := []rune(strings.Join(strings.Fields(text), " "))
	return string(r[:min(len(r), limit)])
}
