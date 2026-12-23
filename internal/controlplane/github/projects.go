package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"remote-agents/internal/controlplane/scm"
)

// graphqlError é um erro da API GraphQL, que responde 200 mesmo quando falha.
type graphqlError struct {
	Type       string `json:"type"`
	Message    string `json:"message"`
	Extensions struct {
		Code string `json:"code"`
	} `json:"extensions"`
}

// schema diz se o servidor não conhece o que a consulta pede, como um GitHub
// Enterprise antigo. O formato não está na documentação: na dúvida, é outra falha.
func (e graphqlError) schema() bool {
	if e.Type != "" {
		return false
	}
	switch e.Extensions.Code {
	case "undefinedField", "undefinedType", "argumentLiteralsIncompatible":
		return true
	}
	return strings.Contains(e.Message, "doesn't exist on type") || strings.HasPrefix(e.Message, "No such type ") ||
		strings.HasPrefix(e.Message, "Argument 'itemTypes' on Field ") && strings.Contains(e.Message, "has an invalid value")
}

// graphql faz uma consulta e decodifica data em out.
func (c *Client) graphql(ctx context.Context, base, token, query string, vars map[string]any, out any) error {
	var resp struct {
		Data   json.RawMessage `json:"data"`
		Errors []graphqlError  `json:"errors"`
	}
	body := map[string]any{"query": query, "variables": vars}
	header, err := c.api.DoHeader(ctx, http.MethodPost, graphqlURL(base), headers(token), body, &resp)
	if err != nil {
		return err
	}
	if len(resp.Errors) > 0 {
		return graphqlFailure(resp.Errors, header)
	}
	return json.Unmarshal(resp.Data, out)
}

// graphqlFailure junta as mensagens; falta de escopo vira ErrUnauthorized, e
// limite de uso, ErrRateLimited.
func graphqlFailure(list []graphqlError, header http.Header) error {
	msgs := make([]string, 0, len(list))
	denied, limited, schema := false, scm.Exhausted(header), true
	for _, e := range list {
		msgs = append(msgs, e.Message)
		denied = denied || e.Type == "INSUFFICIENT_SCOPES" || e.Type == "FORBIDDEN"
		limited = limited || e.Type == "RATE_LIMITED" || strings.Contains(strings.ToLower(e.Message), "rate limit")
		schema = schema && e.schema()
	}
	text := "GitHub: " + strings.Join(msgs, "; ")
	if limited {
		return &scm.RateError{Message: text, Retry: scm.RetryTime(header, time.Now())}
	}
	if denied {
		return fmt.Errorf("%w (%s)", scm.ErrUnauthorized, text)
	}
	return &queryError{kind: list[0].Type, text: text, schema: schema}
}

// queryError é uma consulta que o GitHub entendeu e recusou.
type queryError struct {
	kind, text string
	schema     bool // o servidor não conhece um campo ou tipo da consulta
}

func (e *queryError) Error() string { return e.text }

// statusField é o campo que o GitHub Projects usa como colunas do quadro.
const statusField = "Status"

const projectItemsQuery = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    issue(number: $number) {
      projectItems(first: 20) {
        nodes {
          id
          project {
            id
            title
            field(name: "` + statusField + `") { ... on ProjectV2SingleSelectField { id options { id name } } }
          }
        }
      }
    }
  }
}`

const moveItemMutation = `mutation($project: ID!, $item: ID!, $field: ID!, $option: String!) {
  updateProjectV2ItemFieldValue(input: {projectId: $project, itemId: $item, fieldId: $field, value: {singleSelectOptionId: $option}}) {
    projectV2Item { id }
  }
}`

// projectItem é o cartão de uma issue num projeto.
type projectItem struct {
	ID      string `json:"id"`
	Project struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Field *struct {
			ID      string `json:"id"`
			Options []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"options"`
		} `json:"field"`
	} `json:"project"`
}

// option devolve o ID da opção de Status com o nome da coluna.
func (it projectItem) option(column string) (string, bool) {
	if it.Project.Field == nil {
		return "", false
	}
	for _, o := range it.Project.Field.Options {
		if scm.SameColumn(o.Name, column) {
			return o.ID, true
		}
	}
	return "", false
}

// MoveIssue muda o Status do cartão da issue em cada projeto onde ela está e
// onde a coluna existe.
func (c *Client) MoveIssue(ctx context.Context, base, token, project string, number int, column string) ([]string, error) {
	items, err := c.projectItems(ctx, base, token, project, number)
	if err != nil {
		return nil, err
	}
	return c.moveItems(ctx, base, token, items, column)
}

func (c *Client) moveItems(ctx context.Context, base, token string, items []projectItem, column string) ([]string, error) {
	if len(items) == 0 {
		return nil, scm.ErrNoBoard
	}
	var moved, available []string
	for _, it := range items {
		option, ok := it.option(column)
		if !ok {
			for _, o := range fieldOptions(it) {
				available = scm.AddColumn(available, o)
			}
			continue
		}
		vars := map[string]any{"project": it.Project.ID, "item": it.ID, "field": it.Project.Field.ID, "option": option}
		if err := c.graphql(ctx, base, token, moveItemMutation, vars, &struct{}{}); err != nil {
			return moved, err
		}
		moved = append(moved, it.Project.Title)
	}
	if len(moved) == 0 {
		return nil, &scm.ColumnError{Column: column, Available: available}
	}
	return moved, nil
}

func fieldOptions(it projectItem) []string {
	if it.Project.Field == nil {
		return nil
	}
	names := make([]string, 0, len(it.Project.Field.Options))
	for _, o := range it.Project.Field.Options {
		names = append(names, o.Name)
	}
	return names
}

func (c *Client) projectItems(ctx context.Context, base, token, project string, number int) ([]projectItem, error) {
	owner, name, ok := strings.Cut(project, "/")
	if !ok || strings.Contains(name, "/") {
		return nil, fmt.Errorf("repositório do GitHub inválido: %q (use dono/repositório)", project)
	}
	var data struct {
		Repository *struct {
			Issue *struct {
				ProjectItems struct {
					Nodes []projectItem `json:"nodes"`
				} `json:"projectItems"`
			} `json:"issue"`
		} `json:"repository"`
	}
	vars := map[string]any{"owner": owner, "name": name, "number": number}
	if err := c.graphql(ctx, base, token, projectItemsQuery, vars, &data); err != nil {
		return nil, err
	}
	if data.Repository == nil || data.Repository.Issue == nil {
		return nil, fmt.Errorf("issue #%d não encontrada em %s", number, project)
	}
	return data.Repository.Issue.ProjectItems.Nodes, nil
}
