// Package shell monta linhas de comando para o shell das sessões sem que um
// argumento vire outro comando.
package shell

import "strings"

// Quote protege um argumento entre aspas simples.
//
//	shell.Quote("it's") // 'it'\''s'
func Quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Message protege um texto de várias linhas entre aspas ANSI-C ($'...'), para
// caber numa linha só, como a primeira mensagem de um agente.
//
//	shell.Message("a\nb") // $'a\nb'
func Message(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`, "\r", `\r`, "\t", `\t`)
	return "$'" + r.Replace(s) + "'"
}

// WithMessage acrescenta a mensagem, protegida, ao fim do comando.
func WithMessage(command, message string) string { return command + " " + Message(message) }
