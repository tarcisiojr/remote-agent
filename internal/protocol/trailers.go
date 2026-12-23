package protocol

import (
	"regexp"
	"unicode/utf8"
)

const (
	// MaxTrailer é o tamanho de uma linha no fim da mensagem de commit: o
	// commitlint padrão recusa um rodapé com linhas maiores.
	MaxTrailer = 100
	// MaxTrailers limita as linhas de um commit.
	MaxTrailers = 8
)

var trailerPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z-]{0,39}: \S[^\x00-\x1f\x7f]*$`)

// ValidTrailers confere as linhas "Nome: valor" que o agentd põe nos commits.
func ValidTrailers(trailers []string) bool {
	if len(trailers) > MaxTrailers {
		return false
	}
	for _, t := range trailers {
		if utf8.RuneCountInString(t) > MaxTrailer || !trailerPattern.MatchString(t) {
			return false
		}
	}
	return true
}

// DrivenBy é a linha dos commits de uma sandbox que outra pessoa conduziu.
func DrivenBy(name string) string { return "Driven-By: " + name }
