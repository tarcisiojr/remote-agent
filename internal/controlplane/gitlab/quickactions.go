package gitlab

import (
	"regexp"
	"strings"
)

// quickAction é uma linha que o GitLab executaria em vez de publicar, com a
// conta da pessoa: "/ready" tira o MR do rascunho, "/approve" o aprova e
// "/create_merge_request" abre outro. Um caminho, como /etc/hosts, não é.
var quickAction = regexp.MustCompile(`(?m)^([^\S\n]*)/([A-Za-z_]+)([^\S\n]|$)`)

// plainText deixa o texto ser só texto: o que a plataforma publica pode ter sido
// escrito por um agente, e o que muda um MR passa pelas regras dela. O GitLab
// tira os "\r" antes de procurar as ações. A barra invertida some ao exibir.
func plainText(text string) string {
	return quickAction.ReplaceAllString(strings.ReplaceAll(text, "\r", ""), `$1\/$2$3`)
}
