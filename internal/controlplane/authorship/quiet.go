package authorship

import (
	"regexp"
	"strings"
)

// suggestion é o começo de um bloco que o servidor aplicaria no código com um clique.
var suggestion = regexp.MustCompile("(?mi)^((?:[ \\t>*+-]|\\d{1,9}[.)])*(?:`{3,}|~{3,}))[ \\t]*suggestion[^\\n]*$")

// tagStart e entity são o começo de HTML e de um caractere escrito por código.
var (
	tagStart = regexp.MustCompile(`<([A-Za-z/!?])`)
	entity   = regexp.MustCompile(`&([#A-Za-z0-9])`)
)

// reference é o que o servidor liga a outra issue, MR ou PR, onde deixaria um aviso: um
// número com a marca (também depois de dono/repositório) ou o endereço da página.
var (
	reference = regexp.MustCompile(`([#!]|\b(?i:GH)-)(\d)`)
	pageLink  = regexp.MustCompile(`(?i)(/(?:issues|pull|merge_requests|work_items|epics|discussions)/)(\d)`)
)

// Quiet deixa o texto de um agente que leu conteúdo de terceiros ser só texto: ele não
// cita ninguém nem outra issue, não carrega imagens, que levariam dados no endereço, não esconde o
// destino de um link e não oferece código para aplicar. Vale também dentro de blocos de
// código: onde um acaba depende do servidor. O que muda não aparece na página.
func Quiet(text string) string {
	text = suggestion.ReplaceAllString(strings.ReplaceAll(text, "\r", ""), "$1")
	text = tagStart.ReplaceAllString(text, "<"+zeroWidth+"$1")
	text = entity.ReplaceAllString(text, "&"+zeroWidth+"$1")
	text = reference.ReplaceAllString(text, "$1"+zeroWidth+"$2")
	text = pageLink.ReplaceAllString(text, "$1"+zeroWidth+"$2")
	return strings.NewReplacer("@", "@"+zeroWidth, "![", "!"+zeroWidth+"[", "](", "]"+zeroWidth+"(", "]:", "]"+zeroWidth+":", "][", "]"+zeroWidth+"[").Replace(text)
}
