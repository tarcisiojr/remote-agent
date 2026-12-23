package authorship

import (
	"regexp"
	"strings"
)

// suggestion é o começo de um bloco que o servidor aplicaria no código com um clique.
var suggestion = regexp.MustCompile("(?mi)^([ \\t>*+-]*(?:`{3,}|~{3,}))[ \\t]*suggestion[^\\n]*$")

// tagStart e entity são o começo de HTML e de um caractere escrito por código.
var (
	tagStart = regexp.MustCompile(`<([A-Za-z/!?])`)
	entity   = regexp.MustCompile(`&([#A-Za-z])`)
)

// Quiet deixa o texto de um agente que leu conteúdo de terceiros ser só texto: ele não
// cita ninguém, não carrega imagens, que levariam dados no endereço, não esconde o
// destino de um link e não oferece código para aplicar. Vale também dentro de blocos de
// código: onde um acaba depende do servidor. O que muda não aparece na página.
func Quiet(text string) string {
	text = suggestion.ReplaceAllString(strings.ReplaceAll(text, "\r", ""), "$1")
	text = tagStart.ReplaceAllString(text, "<"+zeroWidth+"$1")
	text = entity.ReplaceAllString(text, "&"+zeroWidth+"$1")
	return strings.NewReplacer("@", "@"+zeroWidth, "![", "!"+zeroWidth+"[", "](", "]"+zeroWidth+"(", "]:", "]"+zeroWidth+":", "][", "]"+zeroWidth+"[").Replace(text)
}
