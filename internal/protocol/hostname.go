package protocol

import "strings"

const (
	maxHostname = 253
	maxLabel    = 63
)

// ValidHostname diz se o nome, em minúsculas e sem o ponto final, pode ser o de um site.
// Quem escreve o nome de um destino recusado é a sandbox: sem conferir, ele teria qualquer
// tamanho e conteúdo.
func ValidHostname(name string) bool {
	if name == "" || len(name) > maxHostname {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if label == "" || len(label) > maxLabel || strings.ContainsFunc(label, notInName) {
			return false
		}
	}
	return true
}

func notInName(c rune) bool {
	return (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_'
}
