package profiles

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"remote-agents/internal/adapter"
	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

const (
	skillFile           = "SKILL.md"
	maxSkillDescription = 1024
)

// documents são as extensões de quem só é lido; scripts, as do que se executa.
// Um arquivo sem extensão só entra se for um dos nomes de plainNames.
var (
	documents  = []string{".md", ".txt", ".json", ".yaml", ".yml", ".toml", ".csv", ".tsv", ".xml", ".html", ".css", ".svg", ".sql", ".tmpl"}
	scripts    = []string{".sh", ".bash", ".py", ".js", ".mjs", ".cjs", ".ts", ".rb", ".pl", ".go"}
	plainNames = []string{"LICENSE", "NOTICE", "README"}
)

// parsedSkill é o que o SKILL.md e os arquivos dizem de uma skill.
type parsedSkill struct {
	name, description string
	commands          bool
	size              int
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", cp.ErrInvalidInput, fmt.Sprintf(format, args...))
}

// checkSkill confere os arquivos de uma skill contra o formato e as regras. As
// quebras de linha do Windows viram as do Unix, em files.
func checkSkill(files map[string]string, policy cp.ProfilePolicy) (parsedSkill, error) {
	out := parsedSkill{}
	if len(files) > policy.MaxFiles {
		return out, invalid("a skill tem %d arquivos, e o limite é de %d", len(files), policy.MaxFiles)
	}
	if err := checkPaths(slices.Sorted(maps.Keys(files))); err != nil {
		return out, err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		text := strings.ReplaceAll(files[name], "\r\n", "\n")
		if err := checkText(name, text, policy.MaxFileKB); err != nil {
			return out, err
		}
		runs, err := isScript(name, text)
		if err != nil {
			return out, err
		}
		out.commands = out.commands || runs
		out.size += len(name) + len(text)
		files[name] = text
	}
	main, ok := files[skillFile]
	if !ok {
		return out, invalid("falta o arquivo %s na raiz da skill", skillFile)
	}
	fields, err := frontMatter(main)
	if err != nil {
		return out, err
	}
	out.name, out.description = fields["name"], fields["description"]
	if !protocol.ValidSkillName(out.name) {
		return out, invalid("o campo name do %s aceita letras minúsculas, números e hífens, até %d (ex.: revisar-migracao)", skillFile, protocol.MaxSkillName)
	}
	if n := utf8.RuneCountInString(out.description); n == 0 || n > maxSkillDescription {
		return out, invalid("o campo description do %s diz quando usar a skill, em até %d caracteres", skillFile, maxSkillDescription)
	}
	out.commands = out.commands || adapter.SkillRunsAlone(slices.Collect(maps.Keys(fields)), main)
	if out.commands && !policy.Commands {
		return out, invalid("a skill traz scripts ou comandos que rodam sozinhos (hooks, allowed-tools ou !`comando`), e a organização ou o time não os aceita")
	}
	return out, nil
}

// checkPaths recusa os caminhos fora do padrão e os que se confundem num sistema
// que não distingue maiúsculas, inclusive um arquivo com o nome de uma pasta.
func checkPaths(names []string) error {
	files, folders := map[string]string{}, map[string]string{}
	for _, name := range names {
		if !protocol.ValidSkillPath(name) {
			return invalid("o caminho %q não é aceito: use letras sem acento, números, \"-\", \"_\" e \".\", sem \"..\" nem nomes que comecem com ponto", name)
		}
		// Um agente poderia tratá-lo como outra skill, que a tela não apresenta.
		if name != skillFile && strings.EqualFold(path.Base(name), skillFile) {
			return invalid("%q: a skill tem um %s só, na raiz", name, skillFile)
		}
		key := strings.ToLower(name)
		if other, ok := files[key]; ok {
			return invalid("%q e %q têm o mesmo nome, sem contar as maiúsculas", other, name)
		}
		files[key] = name
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if other, ok := folders[strings.ToLower(dir)]; ok && other != dir {
				return invalid("as pastas %q e %q têm o mesmo nome, sem contar as maiúsculas", other, dir)
			}
			folders[strings.ToLower(dir)] = dir
		}
	}
	for key, dir := range folders {
		if file, ok := files[key]; ok {
			return invalid("%q é um arquivo e %q, uma pasta", file, dir)
		}
	}
	return nil
}

// checkText aceita só texto que a pessoa consegue rever inteiro na tela.
func checkText(name, text string, maxKB int) error {
	switch {
	case len(text) > maxKB<<10:
		return invalid("%s passa do limite de %d KB por arquivo", name, maxKB)
	case !utf8.ValidString(text) || strings.ContainsRune(text, 0):
		return invalid("%s não é um arquivo de texto", name)
	case strings.ContainsFunc(text, hidden):
		return invalid("%s tem caracteres invisíveis ou de controle", name)
	case cp.LooksLikeSecret(text):
		return invalid("%s parece conter uma credencial; guarde-a em Variáveis de ambiente e cite só o nome", name)
	}
	return nil
}

// hidden inclui os separadores de linha do Unicode, que alguns leitores de YAML
// tomam por quebra de linha. O marcador que compõe emojis não esconde nada.
func hidden(r rune) bool {
	return r == '\u2028' || r == '\u2029' || r != '\u200d' && cp.HiddenRune(r)
}

// isScript diz se o arquivo se executa; o tipo fora das listas é recusado.
func isScript(name, text string) (bool, error) {
	ext := strings.ToLower(path.Ext(name))
	switch {
	case slices.Contains(scripts, ext):
		return true, nil
	case slices.Contains(documents, ext), slices.Contains(plainNames, path.Base(name)):
		return strings.HasPrefix(text, "#!"), nil
	}
	return false, invalid("%s: tipo de arquivo não aceito; use %s", name, strings.Join(append(slices.Clone(documents), scripts...), ", "))
}

// headerKey é uma linha "campo: valor" do cabeçalho.
var headerKey = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9_-]*):(?:[ \t]+(.*))?$`)

// frontMatter lê o cabeçalho YAML do SKILL.md: os campos do primeiro nível e o
// texto dos que são texto. É um subconjunto de propósito: o que ele não
// entende é recusado, para o agente não achar no cabeçalho um campo que a
// conferência não viu.
func frontMatter(text string) (fields map[string]string, err error) {
	header, _, ok := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---\n")
	if !strings.HasPrefix(text, "---\n") || !ok {
		if header, ok = strings.CutSuffix(header, "\n---"); !ok || !strings.HasPrefix(text, "---\n") {
			return nil, invalid("o %s precisa começar com um cabeçalho entre linhas \"---\", com name e description", skillFile)
		}
	}
	// Há leitores que terminam o cabeçalho no primeiro "---", mesmo no meio de
	// uma linha.
	if strings.Contains(header, "---") {
		return nil, invalid("o cabeçalho do %s não pode ter \"---\" no meio do texto", skillFile)
	}
	fields = map[string]string{}
	current, values := "", map[string][]string{}
	for _, line := range strings.Split(header, "\n") {
		trimmed := strings.TrimSpace(line)
		if indented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t"); trimmed == "" || indented && current != "" {
			if current != "" {
				values[current] = append(values[current], trimmed)
			}
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		m := headerKey.FindStringSubmatch(line)
		if m == nil {
			return nil, invalid("não entendi a linha %q do cabeçalho do %s; use \"campo: valor\"", trimmed, skillFile)
		}
		current = m[1]
		if _, repeated := values[current]; repeated {
			return nil, invalid("o campo %s aparece duas vezes no cabeçalho do %s", current, skillFile)
		}
		values[current] = []string{strings.TrimSpace(m[2])}
	}
	for name, lines := range values {
		// Dos outros campos, só o nome importa.
		if fields[name], err = scalar(lines); err != nil && (name == "name" || name == "description") {
			return nil, invalid("o campo %s do %s tem aspas sem fechar", name, skillFile)
		}
	}
	return fields, nil
}

var errQuotes = fmt.Errorf("aspas sem fechar")

// scalar junta as linhas de um valor de texto do YAML, com ou sem aspas ou
// marca de bloco (">" ou "|").
func scalar(lines []string) (string, error) {
	first := lines[0]
	if strings.HasPrefix(first, ">") || strings.HasPrefix(first, "|") {
		return strings.Join(strings.Fields(strings.Join(lines[1:], " ")), " "), nil
	}
	text := strings.TrimSpace(strings.Join(lines, " "))
	for _, quote := range []string{`"`, "'"} {
		if !strings.HasPrefix(text, quote) {
			continue
		}
		inner, ok := strings.CutSuffix(text[1:], quote)
		if !ok {
			return "", errQuotes
		}
		if quote == "'" {
			return strings.ReplaceAll(inner, "''", "'"), nil
		}
		return strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\n`, " ").Replace(inner), nil
	}
	if text, _, comment := strings.Cut(text, " #"); comment {
		return strings.TrimSpace(text), nil
	}
	return text, nil
}
