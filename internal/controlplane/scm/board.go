package scm

import (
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
}

// Ações conferidas no token.
const (
	KeyContents      = "contents"
	KeyMergeRequests = "merge_requests"
	KeyIssues        = "issues"
	KeyBoards        = "boards"
	KeyWorkflows     = "workflows"
)
