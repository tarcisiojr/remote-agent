package github

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// noStatus é a coluna dos cartões sem Status, que o GitHub mostra à parte.
const noStatus = "none"

const boardFields = `id title url closed field(name: "` + statusField + `") { ... on ProjectV2SingleSelectField { id options { id name } } }`

// Os projetos ligados ao repositório vêm antes; os outros do dono também podem
// ter issues dele.
const linkedBoardsQuery = `query($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) { projectsV2(first: 100) { nodes { ` + boardFields + ` } } }
}`

const ownerBoardsQuery = `query($owner: String!) {
  repositoryOwner(login: $owner) { ... on ProjectV2Owner { projectsV2(first: 50) { nodes { ` + boardFields + ` } } } }
}`

const boardQuery = `query($board: ID!) { node(id: $board) { ... on ProjectV2 { ` + boardFields + ` } } }`

const cardFields = `id isArchived
  fieldValueByName(name: "` + statusField + `") { ... on ProjectV2ItemFieldSingleSelectValue { optionId } }`

const cardsQuery = `query($board: ID!, $after: String) {
  node(id: $board) { ... on ProjectV2 { items(first: 100, after: $after, orderBy: {field: POSITION, direction: ASC}) {
    pageInfo { hasNextPage endCursor }
    nodes { ` + cardFields + ` content { ... on Issue { number state repository { nameWithOwner } } } }
  } } }
}`

const cardQuery = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) { issue(number: $number) { state projectItems(first: 50) {
    nodes { ` + cardFields + ` project { ` + boardFields + ` } }
  } } }
}`

// moverEvents é quantos eventos da issue são lidos para achar o último movimento.
const moverEvents = 50

var moverQuery = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) { issue(number: $number) {
    timelineItems(last: ` + strconv.Itoa(moverEvents) + `, itemTypes: [PROJECT_V2_ITEM_STATUS_CHANGED_EVENT, CLOSED_EVENT]) { nodes {
      __typename
      ... on ProjectV2ItemStatusChangedEvent { actor { __typename login } status wasAutomated project { id } }
      ... on ClosedEvent { actor { __typename login } }
    } }
  } }
}`

type projectBoard struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Closed bool   `json:"closed"`
	Field  *struct {
		ID      string `json:"id"`
		Options []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"options"`
	} `json:"field"`
}

func (b projectBoard) view() scm.Board {
	out := scm.Board{ID: b.ID, Name: b.Title, URL: b.URL, Columns: []scm.Column{}}
	if b.Field != nil {
		for _, o := range b.Field.Options {
			out.Columns = append(out.Columns, scm.Column{ID: o.ID, Name: o.Name})
		}
	}
	return out
}

type boardCard struct {
	ID         string `json:"id"`
	IsArchived bool   `json:"isArchived"`
	Value      *struct {
		OptionID string `json:"optionId"`
	} `json:"fieldValueByName"`
	Project projectBoard `json:"project"`
	Content struct {
		Number     int    `json:"number"`
		State      string `json:"state"`
		Repository struct {
			NameWithOwner string `json:"nameWithOwner"`
		} `json:"repository"`
	} `json:"content"`
}

func (it boardCard) view(number int, state string) scm.Card {
	column := noStatus
	if it.Value != nil && it.Value.OptionID != "" {
		column = it.Value.OptionID
	}
	return scm.Card{IID: number, Columns: []string{column}, Closed: state == "CLOSED"}
}

// split separa "dono/repositório" nas variáveis das consultas.
func split(project string) (map[string]any, error) {
	owner, name, ok := strings.Cut(project, "/")
	if !ok || strings.Contains(name, "/") {
		return nil, fmt.Errorf("repositório do GitHub inválido: %q (use dono/repositório)", project)
	}
	return map[string]any{"owner": owner, "name": name}, nil
}

type boardNodes struct {
	ProjectsV2 struct {
		Nodes []projectBoard `json:"nodes"`
	} `json:"projectsV2"`
}

// Boards lista os projetos abertos ligados ao repositório e os do dono dele,
// pessoa ou organização.
func (c *Client) Boards(ctx context.Context, base, token, project string) ([]scm.Board, error) {
	vars, err := split(project)
	if err != nil {
		return nil, err
	}
	nodes, err := c.linked(ctx, base, token, project)
	if err != nil {
		return nil, err
	}
	var owned struct {
		Owner *boardNodes `json:"repositoryOwner"`
	}
	// Sem alcance aos do dono, sobram os ligados ao repositório.
	err = c.graphql(ctx, base, token, ownerBoardsQuery, map[string]any{"owner": vars["owner"]}, &owned)
	if err != nil && len(nodes) == 0 {
		return nil, err
	}
	if owned.Owner != nil {
		nodes = append(nodes, owned.Owner.ProjectsV2.Nodes...)
	}
	return openBoards(nodes), nil
}

// linked são os projetos ligados ao repositório.
func (c *Client) linked(ctx context.Context, base, token, project string) ([]projectBoard, error) {
	vars, err := split(project)
	if err != nil {
		return nil, err
	}
	var data struct {
		Repository *boardNodes `json:"repository"`
	}
	if err := c.graphql(ctx, base, token, linkedBoardsQuery, vars, &data); err != nil || data.Repository == nil {
		return nil, err
	}
	return data.Repository.ProjectsV2.Nodes, nil
}

// openBoards são os projetos abertos, sem repetir.
func openBoards(nodes []projectBoard) []scm.Board {
	out, seen := []scm.Board{}, map[string]bool{}
	for _, b := range nodes {
		if b.ID != "" && !b.Closed && !seen[b.ID] {
			seen[b.ID] = true
			out = append(out, b.view())
		}
	}
	return out
}

// boardGone troca pelo erro comum o do GitHub para um projeto que não existe.
func boardGone(err error) error {
	var refused *queryError
	if errors.As(err, &refused) && refused.kind == "NOT_FOUND" {
		return scm.ErrBoardGone
	}
	return err
}

// Board lê um projeto.
func (c *Client) Board(ctx context.Context, base, token, _, board string) (scm.Board, error) {
	var data struct {
		Node *projectBoard `json:"node"`
	}
	if err := c.graphql(ctx, base, token, boardQuery, map[string]any{"board": board}, &data); err != nil {
		return scm.Board{}, boardGone(err)
	}
	if data.Node == nil || data.Node.ID == "" {
		return scm.Board{}, scm.ErrBoardGone
	}
	return data.Node.view(), nil
}

// Cards lê o projeto inteiro: ele reúne vários repositórios, e só as issues
// deste contam.
func (c *Client) Cards(ctx context.Context, base, token, project, board, column string) ([]scm.Card, error) {
	vars, out := map[string]any{"board": board, "after": nil}, []scm.Card{}
	for read := 0; read < scm.MaxCards; {
		var data struct {
			Node *struct {
				Items *struct {
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []boardCard `json:"nodes"`
				} `json:"items"`
			} `json:"node"`
		}
		if err := c.graphql(ctx, base, token, cardsQuery, vars, &data); err != nil {
			return nil, boardGone(err)
		}
		if data.Node == nil || data.Node.Items == nil {
			return nil, scm.ErrBoardGone
		}
		for _, it := range data.Node.Items.Nodes {
			issue := it.Content
			if it.IsArchived || issue.Number == 0 || !strings.EqualFold(issue.Repository.NameWithOwner, project) {
				continue
			}
			if card := it.view(issue.Number, issue.State); column == "" || card.In(column) {
				out = append(out, card)
			}
		}
		page := data.Node.Items.PageInfo
		if !page.HasNextPage {
			return out, nil
		}
		vars["after"] = page.EndCursor
		read += max(len(data.Node.Items.Nodes), 1)
	}
	return nil, scm.ErrBoardTooBig
}

// card acha o cartão da issue no projeto.
func (c *Client) card(ctx context.Context, base, token, project, board string, iid int) (boardCard, scm.Card, error) {
	vars, err := split(project)
	if err != nil {
		return boardCard{}, scm.Card{}, err
	}
	vars["number"] = iid
	var data struct {
		Repository *struct {
			Issue *struct {
				State        string `json:"state"`
				ProjectItems struct {
					Nodes []boardCard `json:"nodes"`
				} `json:"projectItems"`
			} `json:"issue"`
		} `json:"repository"`
	}
	if err := c.graphql(ctx, base, token, cardQuery, vars, &data); err != nil {
		return boardCard{}, scm.Card{}, err
	}
	if data.Repository != nil && data.Repository.Issue != nil {
		for _, it := range data.Repository.Issue.ProjectItems.Nodes {
			if it.Project.ID == board && !it.IsArchived {
				return it, it.view(iid, data.Repository.Issue.State), nil
			}
		}
	}
	return boardCard{}, scm.Card{}, scm.ErrNoCard
}

// Card diz em que Status está a issue.
func (c *Client) Card(ctx context.Context, base, token, project, board string, iid int) (scm.Card, error) {
	_, card, err := c.card(ctx, base, token, project, board, iid)
	return card, err
}

// PlaceCard muda o Status do cartão. No GitHub, ele não depende de a issue estar
// aberta, e nada é reaberto.
func (c *Client) PlaceCard(ctx context.Context, base, token, project, board string, iid int, column string, _ bool) (scm.Card, error) {
	it, card, err := c.card(ctx, base, token, project, board, iid)
	if err != nil || card.In(column) {
		return card, err
	}
	target := it.Project.view()
	if _, ok := target.Column(column); !ok {
		names := []string{}
		for _, col := range target.Columns {
			names = append(names, col.Name)
		}
		return scm.Card{}, &scm.ColumnError{Column: column, Available: names}
	}
	vars := map[string]any{"project": board, "item": it.ID, "field": it.Project.Field.ID, "option": column}
	if err := c.graphql(ctx, base, token, moveItemMutation, vars, &struct{}{}); err != nil {
		return scm.Card{}, err
	}
	card.Columns = []string{column}
	return card, nil
}

// loginOf escreve o login como nos webhooks e na API REST, que põem "[bot]" no de um
// App. A GraphQL não põe, e o robô passaria por uma pessoa de mesmo nome.
func loginOf(kind, login string) string {
	if kind == "Bot" && !strings.HasSuffix(login, scm.BotSuffix) {
		return login + scm.BotSuffix
	}
	return login
}

// CardMover procura na linha do tempo da issue o último movimento. Um servidor
// que ainda não tem esse evento recusa a consulta: aí não há como saber quem foi.
func (c *Client) CardMover(ctx context.Context, base, token, project, board string, iid int, column scm.Column, closed bool) (scm.Mover, error) {
	vars, err := split(project)
	if err != nil {
		return scm.Mover{}, err
	}
	vars["number"] = iid
	type actor struct {
		Type  string `json:"__typename"`
		Login string `json:"login"`
	}
	var data struct {
		Repository *struct {
			Issue *struct {
				TimelineItems struct {
					Nodes []struct {
						Type         string `json:"__typename"`
						Actor        *actor `json:"actor"`
						Status       string `json:"status"`
						WasAutomated bool   `json:"wasAutomated"`
						Project      *struct {
							ID string `json:"id"`
						} `json:"project"`
					} `json:"nodes"`
				} `json:"timelineItems"`
			} `json:"issue"`
		} `json:"repository"`
	}
	err = c.graphql(ctx, base, token, moverQuery, vars, &data)
	var refused *queryError
	if errors.As(err, &refused) && refused.schema {
		return scm.Mover{}, nil
	}
	if err != nil || data.Repository == nil || data.Repository.Issue == nil {
		return scm.Mover{}, err
	}
	nodes := data.Repository.Issue.TimelineItems.Nodes
	for i := len(nodes) - 1; i >= 0; i-- {
		e := nodes[i]
		if closed != (e.Type == "ClosedEvent") || !closed && (e.Project == nil || e.Project.ID != board) {
			continue
		}
		// O último movimento precisa ser o que se vê: outro seria de outra pessoa.
		if !closed && !scm.SameColumn(e.Status, column.Name) {
			return scm.Mover{}, scm.ErrMoverUnsure
		}
		if e.Actor == nil || e.WasAutomated {
			return scm.Mover{}, nil
		}
		return scm.Mover{Login: loginOf(e.Actor.Type, e.Actor.Login)}, nil
	}
	if len(nodes) == moverEvents { // pode estar entre os mais antigos
		return scm.Mover{}, scm.ErrMoverUnsure
	}
	return scm.Mover{}, nil
}
