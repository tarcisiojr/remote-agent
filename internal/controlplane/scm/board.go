package scm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// ErrNoBoard indica que a issue não está em nenhum quadro.
var ErrNoBoard = errors.New("a issue não está em nenhum quadro do projeto")

// ColumnError indica uma coluna que não existe; Available traz as que existem,
// para o agente escolher sem adivinhar.
type ColumnError struct {
	Column    string
	Available []string
}

func (e *ColumnError) Error() string {
	if len(e.Available) == 0 {
		return fmt.Sprintf("a coluna %q não existe e o quadro não tem colunas", e.Column)
	}
	return fmt.Sprintf("a coluna %q não existe; as colunas são: %s", e.Column, strings.Join(e.Available, ", "))
}

// SameColumn compara nomes de coluna sem diferenciar maiúsculas nem espaços nas pontas.
func SameColumn(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// AddColumn acrescenta a coluna à lista, sem repetir.
func AddColumn(list []string, name string) []string {
	if slices.ContainsFunc(list, func(c string) bool { return SameColumn(c, name) }) {
		return list
	}
	return append(list, name)
}

// ErrNoCard indica que a issue não tem cartão no quadro.
var ErrNoCard = errors.New("a issue não está no quadro")

// ErrMoverUnsure indica que o servidor sabe quem moveu, mas o que ele contou não
// bate com o que se vê: a coluna mudou de nome ou o cartão andou de novo.
var ErrMoverUnsure = errors.New("não foi possível confirmar quem moveu o cartão")

// ErrBoardUnlinked indica um quadro que não está ligado ao repositório. Um App instalado
// alcança todos os da organização, e só os ligados são do que a pessoa provou administrar.
var ErrBoardUnlinked = errors.New("o quadro não está ligado a este repositório no servidor")

// ErrBoardGone indica um quadro apagado, ou que o token deixou de ver.
var ErrBoardGone = errors.New("o quadro não existe mais ou o token não o alcança")

// MaxCards limita quantos cartões de um quadro são lidos de uma vez.
const MaxCards = 3000

// ErrBoardTooBig indica um quadro que não dá para acompanhar inteiro.
var ErrBoardTooBig = fmt.Errorf("o quadro tem mais de %d cartões; arquive os antigos", MaxCards)

// Column é uma coluna. ID é o que o servidor não muda ao renomeá-la, quando há.
type Column struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Board é um quadro em que as issues de um projeto aparecem.
type Board struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	URL     string   `json:"url"`
	Columns []Column `json:"columns"`
}

// Column acha uma coluna pelo ID.
func (b Board) Column(id string) (Column, bool) {
	i := slices.IndexFunc(b.Columns, func(c Column) bool { return c.ID == id })
	if i < 0 {
		return Column{}, false
	}
	return b.Columns[i], true
}

// Card é onde está o cartão de uma issue num quadro.
type Card struct {
	IID int
	// Columns costuma ter uma coluna só. No GitLab, a issue com as labels de duas
	// listas aparece nas duas.
	Columns []string
	Closed  bool
}

// In diz se o cartão está na coluna.
func (c Card) In(column string) bool { return slices.Contains(c.Columns, column) }

// Mover é quem pôs um cartão onde ele está. Vazio, o servidor não sabe dizer,
// ou foi uma automação do próprio quadro.
type Mover struct{ Login string }

// BoardClient lê e move os cartões de um quadro escolhido.
type BoardClient interface {
	// Boards lista os quadros em que as issues do projeto podem estar.
	Boards(ctx context.Context, base, token, project string) ([]Board, error)
	// Board lê um quadro; ErrBoardGone se ele não existe mais.
	Board(ctx context.Context, base, token, project, board string) (Board, error)
	// Cards traz, na ordem do quadro, os cartões de issues do projeto que estão
	// na coluna; vazia, em todas.
	Cards(ctx context.Context, base, token, project, board, column string) ([]Card, error)
	// Card diz onde está o cartão de uma issue; ErrNoCard se não está no quadro.
	Card(ctx context.Context, base, token, project, board string, iid int) (Card, error)
	// PlaceCard põe o cartão na coluna e diz onde ele ficou. Coluna que não existe
	// é *ColumnError. reopen deixa reabrir a issue, se a coluna pedir.
	PlaceCard(ctx context.Context, base, token, project, board string, iid int, column string, reopen bool) (Card, error)
	// CardMover diz quem pôs o cartão na coluna ou, com closed, quem fechou a issue.
	// Só devolve vazio se o servidor não tem como saber; na dúvida, é um erro.
	CardMover(ctx context.Context, base, token, project, board string, iid int, column Column, closed bool) (Mover, error)
}

// Estados de uma permissão do token.
const (
	PermissionGranted = "granted"
	PermissionMissing = "missing"
	// PermissionUnknown é o que não dá para conferir sem usar a permissão.
	PermissionUnknown = "unknown"
)

// Permission diz se o token permite uma ação da plataforma.
type Permission struct {
	// Key identifica a ação: contents, merge_requests, issues, boards ou workflows.
	Key   string `json:"key"`
	State string `json:"state"`
	// Detail explica o estado e, quando falta, como conseguir.
	Detail string `json:"detail"`
}

// TokenReport é o que se sabe do token de uma pessoa.
type TokenReport struct {
	// Kind é o tipo do token, como o servidor o chama (ex.: "clássico").
	Kind        string       `json:"kind"`
	Permissions []Permission `json:"permissions"`
	// Unchecked é quantos repositórios ficaram sem conferir, por serem muitos.
	Unchecked int `json:"unchecked,omitempty"`
}

// Ações conferidas no token.
const (
	KeyContents      = "contents"
	KeyMergeRequests = "merge_requests"
	KeyIssues        = "issues"
	KeyBoards        = "boards"
	KeyWorkflows     = "workflows"
	KeyActions       = "actions"
)
