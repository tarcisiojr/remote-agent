package protocol

import "regexp"

// automatic são as respostas que o próprio terminal dá, sem a pessoa: foco, posição do
// cursor, identificação, modos, cores e tamanho.
const automatic = `\x1b\[(?:[IO]|[?>=][0-9;]*c|\??[0-9]+(?:;[0-9]+)+R|\??[0-9;]*n|\??[0-9;]+\$y|\?[0-9]+u|[468];[0-9]+;[0-9]+t)` +
	`|\x1b\][0-9]+;(?:[0-9]+;)?rgba?:[0-9a-fA-F/]+(?:\x07|\x1b\\)|\x1bP[>!01][^\x1b]*\x1b\\`

// mouse são os movimentos, os cliques e a roda, nos formatos SGR e X10.
const mouse = `\x1b\[<[0-9;]+[Mm]|\x1b\[M[\s\S]{3}`

var (
	automaticInput = regexp.MustCompile(`^(?:` + automatic + `)+$`)
	handsOffInput  = regexp.MustCompile(`^(?:` + automatic + `|` + mouse + `)+$`)
)

// AutomaticInput diz se a entrada é só resposta do terminal, sem nada da pessoa.
func AutomaticInput(data []byte) bool { return automaticInput.Match(data) }

// TypedInput diz se a pessoa teclou ou colou. Passar o mouse e rolar não contam.
func TypedInput(data []byte) bool { return len(data) > 0 && !handsOffInput.Match(data) }
