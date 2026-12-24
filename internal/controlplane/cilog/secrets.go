package cilog

import (
	"encoding/base64"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"remote-agents/internal/logging"
)

// Este arquivo esconde o que parece credencial num log. Completa logging.Redact: aqui o texto
// é de fora e longo, e esconder demais custa menos do que mostrar uma credencial.

const (
	// name são os pedaços de nome que dizem que o valor é secreto. pass e pwd ficam à parte:
	// aparecem também em palavras comuns.
	name = `(?:password|passwd|passphrase|senha|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|auth[_-]?key|signing[_-]?key|encryption[_-]?key|credential)`
	// is separa o nome do valor na mesma linha, também num JSON dentro de um texto.
	is = `["'\\]*[ \t]*[:=]+>?[ \t]*`
	// value vai até o fechar das aspas; sem elas, até o espaço, porque uma senha pode ter
	// vírgula, ponto e vírgula e aspas; com aspas que não fecham, até o fim da linha.
	value = `(?:"(?:[^"\\\n]|\\.)*"|'[^'\n]*'|["'][^\n]*|[^\s]+)`
	// prefixes são os de tokens de serviços conhecidos.
	prefixes = `(?:gl[a-z]{2,6}-|gh[pousr]_|github_pat_|xox[a-z]-|npm_|pypi-|AIza|sk-|sk_live_|rk_live_|dop_v1_|hv[sb]\.|SG\.)`
	// registries são os programas cujo login recebe a senha em -p.
	registries = `(?:docker|podman|buildah|skopeo|helm|oras|crane|nerdctl)`
)

var secrets = []struct {
	pattern *regexp.Regexp
	safe    string
}{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----|\z)`), "***"},
	{regexp.MustCompile(`\beyJ[\w-]{8,}\.[\w-]{8,}(?:\.[\w-]*)?`), "***"},
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), "***"},
	// Um token que a largura da tela quebrou em duas linhas.
	{regexp.MustCompile(`(?m)\b` + prefixes + `[\w.-]*\n[\w.-]{16,}$`), "***"},
	{regexp.MustCompile(`\b` + prefixes + `[\w.-]{10,}`), "***"},
	// Até a última arroba antes da barra: a senha pode ter uma.
	{regexp.MustCompile(`://[^\s/"'<>]+@`), "://***@"},
	{regexp.MustCompile(`(?i)\b((?:proxy-)?authorization["'\\]*\s*[:=]\s*["']?)[^\n]+`), "$1***"},
	{regexp.MustCompile(`(?i)\b((?:set-)?cookie["'\\]*[ \t]*[:=][ \t]*)[^\n]+`), "$1***"},
	{regexp.MustCompile(`(?i)(["'\\]auth["'\\]+[ \t]*:[ \t]*\\?"|\b_auth[ \t]*=[ \t]*)[^\s"\\]+`), "$1***"},
	// Na linha de comando, o valor vem depois de um espaço.
	{regexp.MustCompile(`(?i)(\s--?(?:[\w-]*` + name + `[\w-]*|(?:[\w-]*-)?(?:pass|pwd)(?:-[\w-]+)?)[ \t=]+)` + value), "$1***"},
	{regexp.MustCompile(`(\b(?:mysql|mariadb)[\w-]*[ \t](?:[^\n]*?[ \t])?-p)` + value), "$1***"},
	{regexp.MustCompile(`(\b` + registries + `\b[^\n]*?\blogin\b[^\n]*?[ \t]-p[ \t=]*)` + value), "$1***"},
	{regexp.MustCompile(`(\bsshpass[ \t]+-p[ \t]*)` + value), "$1***"},
	{regexp.MustCompile(`(\bcurl\b[^\n]*?[ \t](?:-u|--user)[ \t=]*["']?[^\s:"']+:)[^\s"']+`), "$1***"},
	{regexp.MustCompile(`((?:\b|[\w.-]*[_.-])(?:[pP]ass|[pP]wd)(?:[_.-][\w.-]*)?` + is + `)` + value), "$1***"},
	{regexp.MustCompile(`((?:[\w.-]*[_.-](?:PASS|PWD)(?:[_.-][\w.-]*)?|[\w.-]*[a-z0-9](?:Pass|Pwd))` + is + `)` + value), "$1***"},
	// Sozinhos em maiúsculas, são também o resultado de um teste e a pasta atual.
	{regexp.MustCompile(`(\bPASS=|\bPWD=)[^\s/][^\s]*`), "$1***"},
}

var (
	named = regexp.MustCompile(`(?i)([\w.-]*` + name + `[\w.-]*` + is + `)(` + value + `)`)
	// place é um arquivo com nome de segredo e a linha do erro, que o agente precisa ler.
	place = regexp.MustCompile(`\.[a-z]{1,4}:\d+(?::\d+)*:?$`)
	// keyEnd é o fim de uma chave cujo começo ficou fora do trecho.
	keyEnd = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----`)
	// wrapped é o resto, nas linhas seguintes, de um valor que a largura da tela quebrou.
	wrapped = regexp.MustCompile(`(?m)\*\*\*((?:\n[\w+/=.-]{16,})+)$`)
	// encoded são os trechos que podem ser base64, também em linhas de largura fixa.
	encoded = regexp.MustCompile(`(?:[\w+/-]{60,76}\n)*[\w+/-]{16,}={0,2}`)
	plain   = strings.NewReplacer("-", "+", "_", "/", "\n", "", "=", "")
)

// HideSecrets troca por *** o que parece credencial. Um texto em base64 é aberto uma vez só,
// e sai inteiro se tiver uma: o custo cresce com o tamanho do log, que já vem cortado.
func HideSecrets(text string) string {
	text = encoded.ReplaceAllStringFunc(text, func(s string) string {
		if inside, ok := decode(s); ok && hidePlain(inside) != inside {
			return "***"
		}
		return s
	})
	text = hidePlain(text)
	return wrapped.ReplaceAllStringFunc(text, func(s string) string {
		if strings.ContainsAny(s, "0123456789") {
			return "***"
		}
		return s
	})
}

func hidePlain(text string) string {
	for _, s := range secrets {
		text = s.pattern.ReplaceAllString(text, s.safe)
	}
	text = named.ReplaceAllStringFunc(text, func(s string) string {
		if place.MatchString(s) {
			return s
		}
		return named.ReplaceAllString(s, "$1***")
	})
	if at := keyEnd.FindStringIndex(text); at != nil {
		text = "***" + text[at[1]:]
	}
	return logging.Redact(text)
}

// decode abre um trecho em base64, se o que há nele é texto.
func decode(s string) (string, bool) {
	s = plain.Replace(s)
	if len(s)%4 == 1 {
		s = s[:len(s)-1]
	}
	raw, err := base64.RawStdEncoding.DecodeString(s)
	if err != nil || !utf8.Valid(raw) {
		return "", false
	}
	text := string(raw)
	return text, !strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && !unicode.IsSpace(r) })
}
