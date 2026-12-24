package agentd

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"remote-agents/internal/protocol"
)

// platformServer é o nome do MCP da plataforma no Claude Code, que chama as
// ferramentas dele de mcp__<servidor>__<ferramenta>.
const platformServer = protocol.PlatformMCPServer

// Ferramentas da plataforma que fazem a sessão esperar pela pessoa.
const (
	askTool    = "mcp__" + platformServer + "__ask_human"
	secretTool = "mcp__" + platformServer + "__request_secret"
)

// notice é um motivo para a pessoa olhar a sessão.
type notice struct {
	Kind string    `json:"kind"`
	Tool string    `json:"tool,omitempty"`
	Text string    `json:"text,omitempty"`
	At   time.Time `json:"at"`
}

// hookState é o que se sabe de uma sessão do Claude Code pelos hooks dele.
type hookState struct {
	Conversation string `json:"conversation,omitempty"`
	// Pending guarda, por agente (vazio é o principal), o que espera resposta.
	// Subagentes trabalham em paralelo: um não pode apagar a espera do outro.
	Pending map[string]notice `json:"pending,omitempty"`
	// Finished é como o último turno terminou.
	Finished *notice `json:"finished,omitempty"`
	// Reply é a resposta do agente nesse fim, cortada em protocol.MaxReply (ReplyCut).
	Reply    string `json:"reply,omitempty"`
	ReplyCut bool   `json:"replyCut,omitempty"`
	// Asked é a pergunta feita com ask_human neste turno: quando ele termina, a
	// sessão espera a resposta, em vez de só ter terminado.
	Asked *notice `json:"asked,omitempty"`
	// Wants são as variáveis pedidas com request_secret: quando chegam, o
	// agentd avisa a sessão. Uma nova instrução encerra a espera.
	Wants []string `json:"wants,omitempty"`
	// Working diz que o agente trabalha na instrução recebida em Started.
	Working bool      `json:"working,omitempty"`
	Started time.Time `json:"started,omitzero"`
	// Turn é o turno em curso. Queued diz que há mensagem na fila: o client avisa quando
	// ela entra, com o turno de então, e não avisa quando a tira para começar outro.
	Turn   string `json:"turn,omitempty"`
	Queued bool   `json:"queued,omitempty"`
}

// hookInput são os campos usados dos eventos do Claude Code.
type hookInput struct {
	Event         string `json:"hook_event_name"`
	Conversation  string `json:"session_id"`
	Agent         string `json:"agent_id"`
	Tool          string `json:"tool_name"`
	Message       string `json:"message"`
	Error         string `json:"error"`
	LastMessage   string `json:"last_assistant_message"`
	Prompt        string `json:"prompt"` // de UserPromptSubmit
	Turn          string `json:"prompt_id"`
	BackgroundJob []any  `json:"background_tasks"`
	ToolInput     struct {
		Command      string `json:"command"`
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		URL          string `json:"url"`
		Query        string `json:"query"`
		Description  string `json:"description"`
		Questions    []struct {
			Question string `json:"question"`
		} `json:"questions"`
		Question string `json:"question"` // de ask_human
		Name     string `json:"name"`     // de request_secret
		Reason   string `json:"reason"`
	} `json:"tool_input"`
}

// hookEvents são os eventos assinados e o filtro de ferramenta de cada um.
var hookEvents = map[string]string{
	"SessionStart": "", "UserPromptSubmit": "", "Interrupt": "",
	"PreToolUse":        "AskUserQuestion|ExitPlanMode",
	"PermissionRequest": "", "PermissionDenied": "", "Elicitation": "", "ElicitationResult": "",
	"PostToolUse": "", "PostToolUseFailure": "", "PostToolBatch": "",
	"Stop": "", "StopFailure": "",
}

// waiting descreve o que a ferramenta espera da pessoa.
func (in hookInput) waiting(now time.Time) notice {
	n := notice{Kind: protocol.AlertApproval, Tool: in.Tool, At: now}
	switch in.Tool {
	case "AskUserQuestion":
		n.Kind = protocol.AlertQuestion
		if len(in.ToolInput.Questions) > 0 {
			n.Text = in.ToolInput.Questions[0].Question
		}
	case "ExitPlanMode":
		n.Kind = protocol.AlertPlan
	default:
		n.Text = in.Tool
		for _, detail := range []string{in.ToolInput.Command, in.ToolInput.FilePath, in.ToolInput.URL} {
			if detail != "" {
				n.Text += ": " + detail
				break
			}
		}
	}
	return n
}

// apply atualiza o estado com um evento.
func (s *hookState) apply(in hookInput, now time.Time) {
	if s.Pending == nil {
		s.Pending = map[string]notice{}
	}
	if in.Agent == "" && in.Tool != "" {
		s.Working = true // também o que ele retoma sozinho, sem uma instrução
	}
	switch in.Event {
	case "SessionStart":
		if in.Agent == "" {
			*s = hookState{Conversation: in.Conversation}
		}
	case "UserPromptSubmit":
		queued := s.Working && in.Turn != "" && in.Turn == s.Turn
		*s = hookState{Conversation: s.Conversation, Working: true, Started: now, Turn: in.Turn, Queued: queued}
	case "Interrupt":
		*s = hookState{Conversation: s.Conversation, Started: s.Started}
	case "PreToolUse", "PermissionRequest":
		s.Pending[in.Agent] = in.waiting(now)
	case "Elicitation":
		s.Pending[in.Agent] = notice{Kind: protocol.AlertQuestion, Text: in.Message, At: now}
	case "ElicitationResult", "PostToolBatch":
		delete(s.Pending, in.Agent)
		if in.Event == "PostToolBatch" && in.Agent == "" {
			s.Queued = false // o que estava na fila entra neste mesmo turno
		}
	case "PostToolUse", "PostToolUseFailure", "PermissionDenied":
		if in.Event == "PostToolUse" {
			s.askedHuman(in, now)
		}
		// Outra ferramenta do mesmo lote pode terminar antes da que espera.
		w, done := s.Pending[in.Agent], in.waiting(now)
		if w.Tool == done.Tool && (w.Kind != protocol.AlertApproval || w.Text == done.Text) {
			delete(s.Pending, in.Agent)
		}
	case "Stop", "StopFailure":
		if in.Agent != "" {
			return
		}
		asked := s.Asked
		s.Pending, s.Finished, s.Asked = nil, &notice{Kind: protocol.AlertDone, Text: firstLine(in.LastMessage), At: now}, nil
		s.Reply = cutText(in.LastMessage, protocol.MaxReply)
		s.ReplyCut = len(s.Reply) < len(in.LastMessage)
		s.Working = len(in.BackgroundJob) > 0 || s.Queued // volta sozinho
		s.Queued = false
		if in.Event == "StopFailure" {
			s.Finished.Kind, s.Finished.Text = protocol.AlertError, in.Error
		} else if asked != nil {
			s.Finished = &notice{Kind: asked.Kind, Text: asked.Text, At: now}
		} else if len(in.BackgroundJob) > 0 {
			s.Finished = nil
		}
	}
}

// askedHuman guarda o que o agente pediu à pessoa pelas ferramentas da plataforma.
func (s *hookState) askedHuman(in hookInput, now time.Time) {
	switch {
	case in.Tool == askTool && in.ToolInput.Question != "":
		s.Asked = &notice{Kind: protocol.AlertQuestion, Text: firstLine(in.ToolInput.Question), At: now}
	case in.Tool == secretTool && in.ToolInput.Name != "":
		text := "Pede a variável " + in.ToolInput.Name
		if reason := firstLine(in.ToolInput.Reason); reason != "" {
			text += ": " + reason
		}
		s.Asked = &notice{Kind: protocol.AlertQuestion, Text: text, At: now}
		if !slices.Contains(s.Wants, in.ToolInput.Name) {
			s.Wants = append(s.Wants, in.ToolInput.Name)
		}
	}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// decodeHook lê um evento. tool_input varia com a ferramenta: campos de outro
// tipo são ignorados em vez de perder o evento.
func decodeHook(r io.Reader) (hookInput, error) {
	var in hookInput
	err := json.NewDecoder(r).Decode(&in)
	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &mismatch) {
		err = nil
	}
	return in, err
}

// RunHook trata um evento do Claude Code ("agentd hook <arquivo>"), atualizando
// o arquivo de estado da sessão.
func RunHook(path string, stdin io.Reader) error {
	in, err := decodeHook(stdin)
	if err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	// Ferramentas em paralelo disparam hooks ao mesmo tempo.
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	now := time.Now().UTC()
	state := readHookState(path)
	state.apply(in, now)
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	err = errors.Join(os.WriteFile(path+".tmp", data, 0o600), os.Rename(path+".tmp", path))
	if a, ok := in.activity(now); ok {
		// O diário é para a pessoa revisar depois: sem ele, o alerta continua.
		err = errors.Join(err, appendJournal(path+".log", a))
	}
	return err
}

// readHookState lê o estado; ilegível ou ausente, devolve o vazio.
func readHookState(path string) hookState {
	var state hookState
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &state) != nil {
		return hookState{}
	}
	return state
}
