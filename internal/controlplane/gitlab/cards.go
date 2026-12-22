package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// IDs das colunas. Uma lista é uma label, e o prefixo a separa de Open e Closed,
// que são estados da issue.
const (
	labelPrefix  = "label:"
	openColumn   = "state:open"
	closedColumn = "state:closed"
)

func labelColumn(name string) string { return labelPrefix + name }

// view descreve o quadro à plataforma.
func (b board) view(base, project string) scm.Board {
	out := scm.Board{
		ID: strconv.Itoa(b.ID), Name: b.title(), URL: fmt.Sprintf("%s/%s/-/boards/%d", strings.TrimRight(base, "/"), project, b.ID),
		Columns: []scm.Column{{ID: openColumn, Name: columnOpen}},
	}
	for _, l := range b.labels() {
		out.Columns = append(out.Columns, scm.Column{ID: labelColumn(l), Name: l})
	}
	out.Columns = append(out.Columns, scm.Column{ID: closedColumn, Name: columnClosed})
	return out
}

// place diz em que colunas a issue aparece.
func (b board) place(issue issueState) scm.Card {
	card := scm.Card{IID: issue.IID, Closed: issue.State == "closed"}
	if card.Closed {
		card.Columns = []string{closedColumn}
		return card
	}
	for _, l := range b.labels() {
		if slices.Contains(issue.Labels, l) {
			card.Columns = append(card.Columns, labelColumn(l))
		}
	}
	if len(card.Columns) == 0 {
		card.Columns = []string{openColumn}
	}
	return card
}

// Boards lista os quadros do projeto. Os de grupo ficam de fora: a API do
// projeto não os traz.
func (c *Client) Boards(ctx context.Context, base, token, project string) ([]scm.Board, error) {
	var boards []board
	if err := c.do(ctx, base, token, http.MethodGet, "/projects/"+url.PathEscape(project)+"/boards?per_page=100", nil, &boards); err != nil {
		return nil, err
	}
	out := make([]scm.Board, 0, len(boards))
	for _, b := range boards {
		out = append(out, b.view(base, project))
	}
	return out, nil
}

func (c *Client) board(ctx context.Context, base, token, project, id string) (board, error) {
	var b board
	err := c.do(ctx, base, token, http.MethodGet, "/projects/"+url.PathEscape(project)+"/boards/"+url.PathEscape(id), nil, &b)
	if scm.StatusOf(err) == http.StatusNotFound {
		err = scm.ErrBoardGone
	}
	return b, err
}

// Board lê um quadro do projeto.
func (c *Client) Board(ctx context.Context, base, token, project, id string) (scm.Board, error) {
	b, err := c.board(ctx, base, token, project, id)
	if err != nil {
		return scm.Board{}, err
	}
	return b.view(base, project), nil
}

// cardsPage é quantas issues vêm por vez, o máximo do GitLab.
const cardsPage = 100

// Cards lê as issues abertas da coluna, na ordem em que o quadro as mostra.
func (c *Client) Cards(ctx context.Context, base, token, project, id, column string) ([]scm.Card, error) {
	b, err := c.board(ctx, base, token, project, id)
	if err != nil {
		return nil, err
	}
	query := url.Values{"state": {"opened"}, "order_by": {"relative_position"}, "sort": {"asc"}, "per_page": {strconv.Itoa(cardsPage)}}
	if label, ok := strings.CutPrefix(column, labelPrefix); ok {
		query.Set("labels", label)
	}
	out := []scm.Card{}
	for page := 1; page <= scm.MaxCards/cardsPage; page++ {
		query.Set("page", strconv.Itoa(page))
		var issues []issueState
		if err := c.do(ctx, base, token, http.MethodGet, "/projects/"+url.PathEscape(project)+"/issues?"+query.Encode(), nil, &issues); err != nil {
			return nil, err
		}
		for _, issue := range issues {
			if card := b.place(issue); column == "" || card.In(column) {
				out = append(out, card)
			}
		}
		if len(issues) < cardsPage {
			return out, nil
		}
	}
	return nil, scm.ErrBoardTooBig
}

func (c *Client) issue(ctx context.Context, base, token, project string, iid int) (issueState, error) {
	var issue issueState
	err := c.do(ctx, base, token, http.MethodGet, fmt.Sprintf("/projects/%s/issues/%d", url.PathEscape(project), iid), nil, &issue)
	if scm.StatusOf(err) == http.StatusNotFound {
		err = scm.ErrNoCard
	}
	return issue, err
}

// Card diz onde a issue aparece no quadro.
func (c *Client) Card(ctx context.Context, base, token, project, id string, iid int) (scm.Card, error) {
	b, err := c.board(ctx, base, token, project, id)
	if err != nil {
		return scm.Card{}, err
	}
	issue, err := c.issue(ctx, base, token, project, iid)
	if err != nil {
		return scm.Card{}, err
	}
	return b.place(issue), nil
}

// PlaceCard faz o que arrastar o cartão faz: troca a label da lista e, se for o
// caso, fecha ou reabre a issue.
func (c *Client) PlaceCard(ctx context.Context, base, token, project, id string, iid int, column string, reopen bool) (scm.Card, error) {
	b, err := c.board(ctx, base, token, project, id)
	if err != nil {
		return scm.Card{}, err
	}
	target, ok := b.view(base, project).Column(column)
	if !ok {
		return scm.Card{}, &scm.ColumnError{Column: strings.TrimPrefix(column, labelPrefix), Available: columns([]board{b})}
	}
	issue, err := c.issue(ctx, base, token, project, iid)
	if err != nil {
		return scm.Card{}, err
	}
	change, _, err := planMove([]board{b}, issue, target.Name)
	if err != nil {
		return scm.Card{}, err
	}
	if change.State == scm.IssueOpen && !reopen {
		change.State = ""
	}
	if change.State != "" || len(change.AddLabels)+len(change.RemoveLabels) > 0 {
		if err := c.UpdateIssue(ctx, base, token, project, iid, change); err != nil {
			return scm.Card{}, err
		}
	}
	if issue.State == "closed" && change.State == "" {
		return b.place(issue), nil // fechada, ela fica em Closed com qualquer label
	}
	return scm.Card{IID: iid, Columns: []string{column}, Closed: column == closedColumn}, nil
}

// CardMover não sabe dizer: no GitLab, quem moveu vem no webhook.
func (c *Client) CardMover(context.Context, string, string, string, string, int, scm.Column, bool) (scm.Mover, error) {
	return scm.Mover{}, nil
}
