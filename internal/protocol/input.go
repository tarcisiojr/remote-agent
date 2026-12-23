package protocol

import "regexp"

// automatic são as respostas que o próprio terminal dá, sem a pessoa: foco, posição do
// cursor, identificação, modos, cores e tamanho. É uma lista fechada, e nenhum trecho
// livre aceita caracteres de controle: na dúvida, foi a pessoa.
const automatic = `\x1b\[(?:[IO]` +
	`|[?>=][0-9;]{0,40}c` + // que terminal é
	`|\??[0-9]{1,4}(?:;[0-9]{1,4}){1,2}R` + // onde está o cursor
	`|0n|\?997;[12]n` + // se está bem; se o tema é claro ou escuro
	`|\??[0-9]{1,5};[0-4]\$y` + // que modos conhece
	`|\?[0-9]{1,2}u` + // o teclado
	`|[468];[0-9]{1,5};[0-9]{1,5}t)` + // o tamanho
	`|\x1b\](?:1[0-2]|4;[0-9]{1,3});rgba?:[0-9a-fA-F]{1,4}(?:/[0-9a-fA-F]{1,4}){2,3}(?:\x07|\x1b\\)` + // as cores
	`|\x1bP(?:>\|[ -~]{1,64}|!\|[0-9a-fA-F]{1,16}|[01]\$r[ -~]{0,64}|[01]\+r[0-9a-fA-F=;]{0,256})\x1b\\` // nome, série e ajustes

// mouse são os movimentos, os cliques e a roda, nos formatos SGR e X10.
const mouse = `\x1b\[<[0-9;]+[Mm]|\x1b\[M[\s\S]{3}`

var (
	automaticInput = regexp.MustCompile(`^(?:` + automatic + `)+$`)
	handsOffInput  = regexp.MustCompile(`^(?:` + automatic + `|` + mouse + `)+$`)
	enterInput     = regexp.MustCompile(`^(?:\r|\n|\x1bOM|\x1b\[13(?:;[0-9:]+)?u)+$`)
)

// AutomaticInput diz se a entrada é só resposta do terminal, sem nada da pessoa. Quem
// escreve o próprio cliente manda o que quiser nesse formato: o que não é confiável, e
// foi tomado por automático, não pode seguir para a sessão.
func AutomaticInput(data []byte) bool { return automaticInput.Match(data) }

// TypedInput diz se a pessoa teclou ou colou. Passar o mouse e rolar não contam.
func TypedInput(data []byte) bool { return len(data) > 0 && !handsOffInput.Match(data) }

// EnterInput diz se a entrada é só a tecla Enter.
func EnterInput(data []byte) bool { return enterInput.Match(data) }
