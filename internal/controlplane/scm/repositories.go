package scm

import (
	"net/http"
	"strings"
)

// RepoPageSize é quantos repositórios uma busca procura devolver por vez.
const RepoPageSize = 50

// RepoQuery procura repositórios que o token alcança.
type RepoQuery struct {
	Term string // parte do caminho; vazio traz todos
	Page int    // a partir de 1
}

// RepoPage é um trecho da busca.
type RepoPage struct {
	Paths []string // como "acme/api"
	Next  int      // página seguinte; 0 se acabou
}

// HasNextPage diz se a resposta de uma lista tem continuação. GitHub e GitLab
// mandam o endereço dela no cabeçalho Link.
func HasNextPage(header http.Header) bool {
	return strings.Contains(strings.Join(header.Values("Link"), ","), `rel="next"`)
}
