package github

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"remote-agents/internal/controlplane/scm"
)

// Permissões de cada operação, com os nomes do GitHub. A leitura de metadata todo
// token de App já tem.
var (
	readCode    = need(scm.Permissions{"contents": "read"})
	readPulls   = need(scm.Permissions{"pull_requests": "read"})
	writePulls  = need(scm.Permissions{"pull_requests": "write"})
	writeLines  = need(scm.Permissions{"pull_requests": "write", "contents": "read"})
	readIssues  = need(scm.Permissions{"issues": "read"})
	writeIssues = need(scm.Permissions{"issues": "write"})
	readClosing = need(scm.Permissions{"issues": "read", "pull_requests": "read"})
	readBoards  = need(scm.Permissions{"organization_projects": "read", "issues": "read"})
	writeBoards = need(scm.Permissions{"organization_projects": "write", "issues": "read"})
	readActions = need(scm.Permissions{"actions": "read"})
	readRepo    = need(scm.Permissions{"metadata": "read"})
	// Sem Workflows, o GitHub só recusa o push que mexe em .github/workflows.
	pushCode = scm.RepoAccess{Need: scm.Permissions{"contents": "write"}, Want: scm.Permissions{"workflows": "write"}}
)

func need(p scm.Permissions) scm.RepoAccess { return scm.RepoAccess{Need: p} }

func gitAccess(push bool) scm.RepoAccess {
	if push {
		return pushCode
	}
	return readCode
}

// WithInstallations faz o conector trabalhar também com as contas por App instalado:
// cada operação usa um token só do repositório e das permissões dela.
func WithInstallations(p scm.Provider, client *Client, refs *scm.References) scm.Provider {
	p.Client, p.GitAccess, p.References = &installed{client, refs}, gitAccess, refs
	return p
}

// installed é o Client que aceita uma referência no lugar do token. O método que não
// está aqui a mandaria como veio, e o GitHub a recusaria.
type installed struct {
	*Client
	refs *scm.References
}

var _ scm.Client = (*installed)(nil)

// errNeedsRepo recusa o que não é de um repositório.
var errNeedsRepo = errors.New("a conta por instalação do App só trabalha num repositório de cada vez")

// use faz a operação com o token certo. Se o GitHub a nega, a conta é conferida: ela
// pode ter perdido a instalação ou o repositório.
func use[T any](ctx context.Context, c *installed, token, project string, access scm.RepoAccess, do func(token string) (T, error)) (T, error) {
	var none T
	own, err := c.refs.Resolve(ctx, token, project, access)
	if err != nil {
		return none, err
	}
	out, err := do(own)
	if denied(err) {
		if why := c.refs.Refused(ctx, token, project, access); why != nil {
			return none, why
		}
	}
	return out, err
}

func denied(err error) bool {
	status := scm.StatusOf(err)
	return (status == http.StatusForbidden || status == http.StatusNotFound) && !errors.Is(err, scm.ErrRateLimited)
}

// act é use para o que só devolve erro.
func act(ctx context.Context, c *installed, token, project string, access scm.RepoAccess, do func(token string) error) error {
	_, err := use(ctx, c, token, project, access, func(token string) (struct{}, error) { return struct{}{}, do(token) })
	return err
}

func (c *installed) CurrentUser(ctx context.Context, base, token string) (string, error) {
	if scm.IsRef(token) {
		return "", errNeedsRepo
	}
	return c.Client.CurrentUser(ctx, base, token)
}

func (c *installed) SearchRepositories(ctx context.Context, base, token string, q scm.RepoQuery) (scm.RepoPage, error) {
	if scm.IsRef(token) {
		return scm.RepoPage{}, errNeedsRepo
	}
	return c.Client.SearchRepositories(ctx, base, token, q)
}

func (c *installed) Permissions(ctx context.Context, base, token string, repos []string) (scm.TokenReport, error) {
	if scm.IsRef(token) {
		return c.refs.Report(ctx, token, repos)
	}
	return c.Client.Permissions(ctx, base, token, repos)
}

func (c *installed) CreateMergeRequest(ctx context.Context, base, token, project string, mr scm.MergeRequest) (scm.CreatedMR, error) {
	return use(ctx, c, token, project, writePulls, func(token string) (scm.CreatedMR, error) {
		return c.Client.CreateMergeRequest(ctx, base, token, project, mr)
	})
}

func (c *installed) CommentIssue(ctx context.Context, base, token, project string, iid int, text string) error {
	return act(ctx, c, token, project, writeIssues, func(token string) error { return c.Client.CommentIssue(ctx, base, token, project, iid, text) })
}

func (c *installed) GetIssue(ctx context.Context, base, token, project string, iid int) (scm.Issue, error) {
	return use(ctx, c, token, project, readIssues, func(token string) (scm.Issue, error) { return c.Client.GetIssue(ctx, base, token, project, iid) })
}

func (c *installed) ClosingChanges(ctx context.Context, base, token, project string, iid int) ([]scm.ClosingChange, error) {
	return use(ctx, c, token, project, readClosing, func(token string) ([]scm.ClosingChange, error) {
		return c.Client.ClosingChanges(ctx, base, token, project, iid)
	})
}

func (c *installed) UpdateIssue(ctx context.Context, base, token, project string, iid int, change scm.IssueChange) error {
	return act(ctx, c, token, project, writeIssues, func(token string) error { return c.Client.UpdateIssue(ctx, base, token, project, iid, change) })
}

func (c *installed) CommentMergeRequest(ctx context.Context, base, token, project string, iid int, text string) error {
	return act(ctx, c, token, project, writePulls, func(token string) error {
		return c.Client.CommentMergeRequest(ctx, base, token, project, iid, text)
	})
}

func (c *installed) LabelMergeRequest(ctx context.Context, base, token, project string, iid int, label string) error {
	return act(ctx, c, token, project, writePulls, func(token string) error {
		return c.Client.LabelMergeRequest(ctx, base, token, project, iid, label)
	})
}

func (c *installed) MergeRequestBranch(ctx context.Context, base, token, project string, iid int) (string, error) {
	return use(ctx, c, token, project, readPulls, func(token string) (string, error) {
		return c.Client.MergeRequestBranch(ctx, base, token, project, iid)
	})
}

func (c *installed) OpenChanges(ctx context.Context, base, token, project, branch string) ([]scm.Change, error) {
	return use(ctx, c, token, project, readPulls, func(token string) ([]scm.Change, error) {
		return c.Client.OpenChanges(ctx, base, token, project, branch)
	})
}

func (c *installed) DefaultBranch(ctx context.Context, base, token, project string) (string, error) {
	return use(ctx, c, token, project, readRepo, func(token string) (string, error) { return c.Client.DefaultBranch(ctx, base, token, project) })
}

// onBoard faz a operação no quadro, se ele está ligado ao repositório. A permissão de
// Projects é da organização: o token do App alcançaria os quadros de todos.
func onBoard[T any](ctx context.Context, c *installed, base, token, project, board string, access scm.RepoAccess, do func(token string) (T, error)) (T, error) {
	if !scm.IsRef(token) {
		return do(token)
	}
	return use(ctx, c, token, project, access, func(token string) (T, error) {
		nodes, err := c.linked(ctx, base, token, project)
		if err == nil && !isLinked(nodes, board) {
			err = scm.ErrBoardUnlinked
		}
		if err != nil {
			var none T
			return none, err
		}
		return do(token)
	})
}

func isLinked(nodes []projectBoard, board string) bool {
	return slices.ContainsFunc(nodes, func(b projectBoard) bool { return b.ID == board })
}

// MoveIssue só mexe nos quadros ligados ao repositório; ver onBoard.
func (c *installed) MoveIssue(ctx context.Context, base, token, project string, iid int, column string) ([]string, error) {
	if !scm.IsRef(token) {
		return c.Client.MoveIssue(ctx, base, token, project, iid, column)
	}
	return use(ctx, c, token, project, writeBoards, func(token string) ([]string, error) {
		nodes, err := c.linked(ctx, base, token, project)
		if err != nil {
			return nil, err
		}
		items, err := c.projectItems(ctx, base, token, project, iid)
		if err != nil {
			return nil, err
		}
		all := len(items)
		items = slices.DeleteFunc(items, func(it projectItem) bool { return !isLinked(nodes, it.Project.ID) })
		if all > 0 && len(items) == 0 {
			return nil, scm.ErrBoardUnlinked
		}
		return c.moveItems(ctx, base, token, items, column)
	})
}

// Boards lista só os quadros ligados ao repositório; ver onBoard.
func (c *installed) Boards(ctx context.Context, base, token, project string) ([]scm.Board, error) {
	if !scm.IsRef(token) {
		return c.Client.Boards(ctx, base, token, project)
	}
	return use(ctx, c, token, project, readBoards, func(token string) ([]scm.Board, error) {
		nodes, err := c.linked(ctx, base, token, project)
		return openBoards(nodes), err
	})
}

func (c *installed) Board(ctx context.Context, base, token, project, board string) (scm.Board, error) {
	return onBoard(ctx, c, base, token, project, board, readBoards, func(token string) (scm.Board, error) { return c.Client.Board(ctx, base, token, project, board) })
}

func (c *installed) Cards(ctx context.Context, base, token, project, board, column string) ([]scm.Card, error) {
	return onBoard(ctx, c, base, token, project, board, readBoards, func(token string) ([]scm.Card, error) {
		return c.Client.Cards(ctx, base, token, project, board, column)
	})
}

func (c *installed) Card(ctx context.Context, base, token, project, board string, iid int) (scm.Card, error) {
	return onBoard(ctx, c, base, token, project, board, readBoards, func(token string) (scm.Card, error) {
		return c.Client.Card(ctx, base, token, project, board, iid)
	})
}

func (c *installed) PlaceCard(ctx context.Context, base, token, project, board string, iid int, column string, reopen bool) (scm.Card, error) {
	return onBoard(ctx, c, base, token, project, board, writeBoards, func(token string) (scm.Card, error) {
		return c.Client.PlaceCard(ctx, base, token, project, board, iid, column, reopen)
	})
}

func (c *installed) CardMover(ctx context.Context, base, token, project, board string, iid int, column scm.Column, closed bool) (scm.Mover, error) {
	return onBoard(ctx, c, base, token, project, board, readBoards, func(token string) (scm.Mover, error) {
		return c.Client.CardMover(ctx, base, token, project, board, iid, column, closed)
	})
}

func (c *installed) GetChange(ctx context.Context, base, token, project string, number int) (scm.Change, error) {
	return use(ctx, c, token, project, readPulls, func(token string) (scm.Change, error) { return c.Client.GetChange(ctx, base, token, project, number) })
}

func (c *installed) ChangeFiles(ctx context.Context, base, token, project string, number, limit int) ([]scm.FileDiff, error) {
	return use(ctx, c, token, project, readPulls, func(token string) ([]scm.FileDiff, error) {
		return c.Client.ChangeFiles(ctx, base, token, project, number, limit)
	})
}

func (c *installed) ThreadsBlockMerge(ctx context.Context, base, token, project, branch string) (bool, error) {
	own, err := c.refs.Resolve(ctx, token, project, readCode)
	if err != nil {
		return true, err
	}
	// Na dúvida, true: use devolveria false.
	return c.Client.ThreadsBlockMerge(ctx, base, own, project, branch)
}

func (c *installed) PutChangeNote(ctx context.Context, base, token, project string, number int, id, text string) (string, error) {
	return use(ctx, c, token, project, writePulls, func(token string) (string, error) {
		return c.Client.PutChangeNote(ctx, base, token, project, number, id, text)
	})
}

func (c *installed) PutLineComment(ctx context.Context, base, token, project string, change scm.Change, lc scm.LineComment) (scm.LineComment, error) {
	return use(ctx, c, token, project, writeLines, func(token string) (scm.LineComment, error) {
		return c.Client.PutLineComment(ctx, base, token, project, change, lc)
	})
}

func (c *installed) Maintains(ctx context.Context, base, token, project, username string) (bool, error) {
	return use(ctx, c, token, project, readRepo, func(token string) (bool, error) { return c.Client.Maintains(ctx, base, token, project, username) })
}

func (c *installed) GetChecks(ctx context.Context, base, token, project string, change scm.Change) (scm.Checks, error) {
	return use(ctx, c, token, project, readActions, func(token string) (scm.Checks, error) { return c.Client.GetChecks(ctx, base, token, project, change) })
}

func (c *installed) JobLog(ctx context.Context, base, token, project, job string, limit int) ([]byte, error) {
	return use(ctx, c, token, project, readActions, func(token string) ([]byte, error) { return c.Client.JobLog(ctx, base, token, project, job, limit) })
}

func (c *installed) PipelineVersion(ctx context.Context, base, token, project, commit string) (string, error) {
	return use(ctx, c, token, project, readCode, func(token string) (string, error) {
		return c.Client.PipelineVersion(ctx, base, token, project, commit)
	})
}
