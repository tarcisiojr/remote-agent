package agentd

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Limites do diário de atividade: o arquivo fica ao alcance do agente, então
// tudo que vem dele é conferido e cortado.
const (
	maxJournalFile   = 256 << 10
	maxJournalDetail = 300
	maxActivity      = 300
)

// Tipos de atividade do diário.
const (
	ActivityPrompt   = "prompt"   // instrução recebida
	ActivityEdit     = "edit"     // arquivo criado ou alterado
	ActivityCommand  = "command"  // comando no terminal
	ActivityWeb      = "web"      // página ou busca na internet
	ActivitySubagent = "subagent" // subagente posto para trabalhar
	ActivityPlatform = "platform" // ferramenta da plataforma
	ActivityFailure  = "failure"  // ferramenta que falhou
	ActivityDone     = "done"     // fim do turno
	ActivityError    = "error"    // turno interrompido por erro
)

var activityKinds = []string{
	ActivityPrompt, ActivityEdit, ActivityCommand, ActivityWeb, ActivitySubagent,
	ActivityPlatform, ActivityFailure, ActivityDone, ActivityError,
}

// Activity é um passo do agente numa sessão.
type Activity struct {
	At      time.Time `json:"at"`
	Session string    `json:"session,omitempty"`
	Kind    string    `json:"kind"`
	Tool    string    `json:"tool,omitempty"`
	Detail  string    `json:"detail,omitempty"`
	// Subagent marca o passo de um subagente, e não do agente da sessão.
	Subagent bool `json:"subagent,omitempty"`
}

// toolKinds dá o tipo das ferramentas do Claude Code que entram no diário; as
// de leitura (Read, Grep, Glob) ficam de fora, para o diário mostrar o que mudou.
var toolKinds = map[string]string{
	"Edit": ActivityEdit, "MultiEdit": ActivityEdit, "Write": ActivityEdit, "NotebookEdit": ActivityEdit,
	"Bash": ActivityCommand, "WebFetch": ActivityWeb, "WebSearch": ActivityWeb,
	"Task": ActivitySubagent, "Agent": ActivitySubagent,
}

// activity traduz o evento num passo do diário; ok é falso se não entra.
func (in hookInput) activity(now time.Time) (Activity, bool) {
	a := Activity{At: now, Tool: in.Tool, Subagent: in.Agent != ""}
	switch in.Event {
	case "UserPromptSubmit":
		a.Kind, a.Detail = ActivityPrompt, in.Prompt
	case "Stop":
		a.Kind, a.Detail = ActivityDone, firstLine(in.LastMessage)
	case "StopFailure":
		a.Kind, a.Detail = ActivityError, in.Error
	case "PostToolUse", "PostToolUseFailure":
		a.Kind = toolKinds[in.Tool]
		if strings.HasPrefix(in.Tool, "mcp__"+platformServer+"__") {
			a.Kind, a.Tool = ActivityPlatform, strings.TrimPrefix(in.Tool, "mcp__"+platformServer+"__")
		}
		if a.Kind == "" {
			return a, false
		}
		a.Detail = in.toolDetail()
		if in.Event == "PostToolUseFailure" {
			a.Kind = ActivityFailure
		}
	default:
		return a, false
	}
	if a.Subagent && a.Kind != ActivityEdit && a.Kind != ActivityCommand && a.Kind != ActivityFailure {
		return a, false // os turnos e instruções dos subagentes poluiriam o diário
	}
	return a, true
}

// toolDetail é o alvo da ferramenta: o arquivo, o comando, o endereço.
func (in hookInput) toolDetail() string {
	t := in.ToolInput
	for _, d := range []string{t.FilePath, t.NotebookPath, firstLine(t.Command), t.URL, t.Query, t.Description} {
		if d != "" {
			return d
		}
	}
	return ""
}

// appendJournal acrescenta o passo ao diário da sessão. Cheio, o diário vira
// o arquivo anterior (.1) e recomeça: guarda-se sempre o fim.
func appendJournal(path string, a Activity) error {
	if info, err := os.Stat(path); err == nil && info.Size() > maxJournalFile {
		if err := os.Rename(path, path+".1"); err != nil {
			return err
		}
	}
	a.Detail = cleanDetail(a.Detail)
	line, err := json.Marshal(a)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	return errors.Join(err, f.Close())
}

// cleanDetail deixa o texto numa linha, sem caracteres de controle, e o corta.
func cleanDetail(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))), " ")
	if utf8.RuneCountInString(s) > maxJournalDetail {
		s = string([]rune(s)[:maxJournalDetail-1]) + "…"
	}
	return s
}

// readJournals lê os diários da pasta. sessionOf diz a sessão de cada arquivo
// de estado; a de uma sessão encerrada fica vazia. Volta os últimos passos,
// do mais antigo ao mais novo.
func readJournals(dir string, sessionOf func(file string) string) []Activity {
	files, _ := filepath.Glob(filepath.Join(dir, "*.log"))
	var out []Activity
	for _, f := range files {
		state := strings.TrimSuffix(f, ".log")
		for _, part := range []string{f + ".1", f} {
			out = append(out, readJournal(part, sessionOf(state))...)
		}
	}
	slices.SortStableFunc(out, func(a, b Activity) int { return a.At.Compare(b.At) })
	return out[max(0, len(out)-maxActivity):]
}

func readJournal(path, session string) []Activity {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Activity
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 4096), 64<<10)
	for scanner.Scan() {
		var a Activity
		if json.Unmarshal(scanner.Bytes(), &a) != nil || !slices.Contains(activityKinds, a.Kind) || a.At.IsZero() {
			continue
		}
		a.Session, a.Detail, a.Tool = session, cleanDetail(a.Detail), cleanDetail(a.Tool)
		out = append(out, a)
	}
	return out
}
