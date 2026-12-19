package devcontainer

import (
	"fmt"
	"regexp"
	"strings"
)

// heredoc só existe no BuildKit e confundiria a leitura linha a linha.
var heredoc = regexp.MustCompile(`<<-?\s*["']?[A-Za-z_]`)

var known = map[string]bool{
	"ARG": true, "CMD": true, "ENTRYPOINT": true, "ENV": true, "EXPOSE": true, "HEALTHCHECK": true, "LABEL": true,
	"MAINTAINER": true, "RUN": true, "SHELL": true, "STOPSIGNAL": true, "USER": true, "VOLUME": true, "WORKDIR": true,
}

var directive = regexp.MustCompile(`(?i)^#\s*(syntax|escape|check)\s*=`)

// CheckDockerfile recusa o que o build não pode fazer. FROM e COPY --from só
// aceitam etapas do próprio arquivo e imagens liberadas por allowed; ADD é
// recusado porque baixaria da rede fora do proxy de saída.
func CheckDockerfile(src string, allowed func(image string) bool) error {
	stages := map[string]bool{}
	from := 0
	for _, line := range instructions(src) {
		if directive.MatchString(line) {
			return fmt.Errorf("Dockerfile: a diretiva %q não é aceita", line)
		}
		if heredoc.MatchString(line) {
			return fmt.Errorf("Dockerfile: heredoc (<<) não é aceito; use linhas terminadas em \\")
		}
		words := strings.Fields(line)
		switch op := strings.ToUpper(words[0]); op {
		case "ADD", "ONBUILD":
			return fmt.Errorf("Dockerfile: %s não é aceito; baixe arquivos com RUN curl", op)
		case "FROM":
			args := withoutFlags(words[1:])
			if len(args) == 0 {
				return fmt.Errorf("Dockerfile: FROM sem imagem")
			}
			if !stages[strings.ToLower(args[0])] && !allowed(args[0]) {
				return fmt.Errorf("Dockerfile: a imagem %q não está liberada", args[0])
			}
			if len(args) == 3 && strings.EqualFold(args[1], "AS") {
				stages[strings.ToLower(args[2])] = true
			}
			stages[fmt.Sprint(from)] = true
			from++
		case "COPY":
			source, ok := copySource(words[1:])
			if !ok {
				return fmt.Errorf("Dockerfile: COPY só funciona com --from; não há arquivos locais no build")
			}
			if !stages[strings.ToLower(source)] && !allowed(source) {
				return fmt.Errorf("Dockerfile: a imagem %q não está liberada", source)
			}
		default:
			if !known[op] {
				return fmt.Errorf("Dockerfile: instrução %q desconhecida", words[0])
			}
		}
	}
	if from == 0 {
		return fmt.Errorf("Dockerfile: falta o FROM")
	}
	return nil
}

// instructions junta as linhas continuadas e tira comentários e linhas vazias.
// Diretivas no topo do arquivo são mantidas, para serem recusadas.
func instructions(src string) []string {
	var out []string
	current, top := "", true
	for raw := range strings.Lines(src) {
		// Como o Docker: a continuação une as linhas sem pôr espaço, senão
		// "FRO\" + "M" passaria despercebido aqui e valeria lá.
		raw = strings.TrimRight(raw, " \t\r\n")
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			if top && directive.MatchString(line) {
				out = append(out, line)
			}
			continue
		}
		top = false
		if rest, ok := strings.CutSuffix(raw, `\`); ok {
			current += rest
			continue
		}
		out = append(out, strings.TrimSpace(current+raw))
		current = ""
	}
	if current = strings.TrimSpace(current); current != "" {
		out = append(out, current)
	}
	return out
}

func withoutFlags(words []string) []string {
	for len(words) > 0 && strings.HasPrefix(words[0], "--") {
		words = words[1:]
	}
	return words
}

func copySource(words []string) (string, bool) {
	for _, w := range words {
		if !strings.HasPrefix(w, "--") {
			break
		}
		if source, ok := strings.CutPrefix(strings.ToLower(w), "--from="); ok && source != "" {
			return source, true
		}
	}
	return "", false
}
