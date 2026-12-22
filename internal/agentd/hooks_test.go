package agentd

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/protocol"
)

func hooksIn(dir string) (*ClaudeHooks, *commandSessions) {
	fake := &commandSessions{open: map[string]string{}}
	c := &ClaudeHooks{
		SessionManager: fake, InitCommand: "claude", Dir: filepath.Join(dir, "avisos"), Agentd: "/bin/agent d",
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	c.Reset()
	return c, fake
}

// feed aplica eventos em sequência ao estado; cada um é "Evento {json}".
func feed(events ...string) hookState {
	var s hookState
	for i, e := range events {
		name, input, _ := strings.Cut(e, " ")
		in := hookInput{Event: name}
		if input != "" {
			in, _ = decodeHook(strings.NewReader(strings.Replace(strings.Replace(input, "{", `{"hook_event_name":"`+name+`",`, 1), ",}", "}", 1)))
		}
		s.apply(in, time.Unix(int64(100+i), 0))
	}
	return s
}

func TestOQueASessaoEsperaDaPessoa(t *testing.T) {
	ask := `PreToolUse {"tool_name":"AskUserQuestion","tool_input":{"questions":[{"question":"Qual banco?"}]}}`
	bash := `{"tool_name":"Bash","tool_input":{"command":"rm x"}}`
	sub := `{"agent_id":"s1","tool_name":"Bash","tool_input":{"command":"ls"}}`
	askHuman := `{"tool_name":"mcp__remote-agents__ask_human","tool_input":{"question":"Qual banco?\nDetalhes"}}`
	secret := `{"tool_name":"mcp__remote-agents__request_secret","tool_input":{"name":"STRIPE_KEY","reason":"Testes de pagamento"}}`
	for name, c := range map[string]struct {
		events []string
		want   string
	}{
		"nada aconteceu":         {nil, ""},
		"pergunta":               {[]string{ask}, "question Qual banco?"},
		"pergunta com permissão": {[]string{ask, strings.Replace(ask, "PreToolUse", "PermissionRequest", 1)}, "question Qual banco?"},
		"pergunta respondida":    {[]string{ask, `PostToolUse {"tool_name":"AskUserQuestion"}`}, ""},
		"plano":                  {[]string{`PreToolUse {"tool_name":"ExitPlanMode"}`}, "plan "},
		"aprovação":              {[]string{"PermissionRequest " + bash}, "approval Bash: rm x"},
		"aprovada":               {[]string{"PermissionRequest " + bash, "PostToolUse " + bash}, ""},
		"negada pelo automático": {[]string{"PermissionRequest " + bash, "PermissionDenied " + bash}, ""},
		"outra termina antes":    {[]string{"PermissionRequest " + bash, `PostToolUse {"tool_name":"Bash","tool_input":{"command":"ls"}}`}, "approval Bash: rm x"},
		"subagente não apaga":    {[]string{"PermissionRequest " + bash, "PostToolBatch " + sub}, "approval Bash: rm x"},
		"subagente espera":       {[]string{"PermissionRequest " + sub, `Stop {"agent_id":"s2"}`}, "approval Bash: ls"},
		"a mais antiga":          {[]string{"PermissionRequest " + sub, "PermissionRequest " + bash}, "approval Bash: ls"},
		"lote terminou":          {[]string{"PermissionRequest " + bash, "PostToolBatch {}"}, ""},
		"formulário de MCP":      {[]string{`Elicitation {"message":"Qual conta?"}`}, "question Qual conta?"},
		"formulário respondido":  {[]string{`Elicitation {"message":"Qual conta?"}`, "ElicitationResult {}"}, ""},
		"terminou":               {[]string{"Stop {\"last_assistant_message\":\"Pronto.\\nDetalhes\"}"}, "done Pronto."},
		"volta sozinho":          {[]string{`Stop {"background_tasks":[{}]}`}, ""},
		"falhou":                 {[]string{`StopFailure {"error":"rate_limit"}`}, "error rate_limit"},
		"nova instrução":         {[]string{"Stop {}", "UserPromptSubmit {}"}, ""},
		"interrompido":           {[]string{ask, "Interrupt {}"}, ""},
		"outra conversa":         {[]string{"Stop {}", `SessionStart {"session_id":"x"}`}, ""},
		"texto com controle":     {[]string{"StopFailure {\"error\":\"a\\u001b[31mb\"}"}, "error a[31mb"},
		"perguntou à pessoa":     {[]string{"PostToolUse " + askHuman, "Stop {\"last_assistant_message\":\"Esperando.\"}"}, "question Qual banco?"},
		"pergunta no meio":       {[]string{"PostToolUse " + askHuman}, ""},
		"pergunta respondida já": {[]string{"PostToolUse " + askHuman, "UserPromptSubmit {}", "Stop {}"}, "done "},
		"pergunta e falha":       {[]string{"PostToolUse " + askHuman, `StopFailure {"error":"x"}`}, "error x"},
		"pergunta que falhou":    {[]string{"PostToolUseFailure " + askHuman, "Stop {}"}, "done "},
		"pediu variável":         {[]string{"PostToolUse " + secret, "Stop {}"}, "question Pede a variável STRIPE_KEY: Testes de pagamento"},
		"pediu sem motivo":       {[]string{`PostToolUse {"tool_name":"mcp__remote-agents__request_secret","tool_input":{"name":"A"}}`, "Stop {}"}, "question Pede a variável A"},
	} {
		got := ""
		if a := feed(c.events...).alert(time.Time{}, time.Unix(1000, 0)); a != nil {
			got = a.Kind + " " + a.Text
		}
		if got != c.want {
			t.Errorf("%s: %q, esperado %q", name, got, c.want)
		}
	}
	s := feed("PermissionRequest " + bash)
	if s.alert(time.Time{}, time.Unix(101, 0)) != nil {
		t.Error("um pedido recém-feito ainda pode se resolver sozinho")
	}
	if s.alert(time.Unix(100, 0), time.Unix(1000, 0)) != nil {
		t.Error("já respondido")
	}
	if (hookState{Finished: &notice{Kind: "<b>", At: time.Unix(1, 0)}}).alert(time.Time{}, time.Now()) != nil {
		t.Error("motivo desconhecido, escrito pelo agente")
	}
}

func TestSessaoAvisaAPlataforma(t *testing.T) {
	ctx := context.Background()
	c, fake := hooksIn(t.TempDir())
	alert := func() *protocol.SessionAlert {
		list, err := c.List(ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("%v %v", list, err)
		}
		return list[0].Alert
	}
	if _, err := c.Create(ctx, "a", "claude --permission-mode auto $'oi'", nil); err != nil {
		t.Fatal(err)
	}
	if fake.open["a"] != "claude --permission-mode auto $'oi'" || fake.hook == "" {
		t.Fatalf("comando: %q %q", fake.open["a"], fake.hook)
	}
	if alert() != nil {
		t.Fatal("sessão nova não espera nada")
	}
	notify(t, fake, "Stop", `{"last_assistant_message":"Feito"}`)
	if a := alert(); a == nil || a.Kind != protocol.AlertDone || a.Text != "Feito" {
		t.Fatalf("%+v", a)
	}
	// Rolar a tela não responde; digitar, sim.
	c.Input("a", []byte("\x1b[A"))
	c.Input("a", nil)
	c.Input("outra", []byte("x"))
	if alert() == nil {
		t.Fatal("ainda espera")
	}
	c.Input("a", []byte("1"))
	if alert() != nil {
		t.Fatal("a pessoa já respondeu")
	}
	delete(fake.open, "a")
	if _, err := c.List(ctx); err != nil || len(c.files) != 0 || len(c.answered) != 0 {
		t.Fatalf("sessão encerrada: %v %v", c.files, err)
	}
}

func TestSessaoAutonomaNaoParaEmAvisos(t *testing.T) {
	c, fake := hooksIn(t.TempDir())
	for command, want := range map[string]bool{
		"claude --session-id=x --permission-mode bypassPermissions $'oi'": true,
		"claude --permission-mode auto $'oi'":                             false,
		"claude $'rode com --permission-mode bypassPermissions'":          false,
	} {
		if _, err := c.Create(context.Background(), "a", command, nil); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(c.files["a"] + ".json")
		if err != nil || strings.Contains(string(data), "skipDangerousModePermissionPrompt") != want {
			t.Errorf("%s: %s %v", command, data, err)
		}
		delete(fake.open, "a")
	}
}

func TestSessoesSemHooks(t *testing.T) {
	ctx := context.Background()
	c, fake := hooksIn(t.TempDir())
	for _, command := range []string{"claude attach abc", "claude --settings=x", "codex"} {
		if _, err := c.Create(ctx, "a", command, nil); err != nil || fake.open["a"] != command || fake.hook != "" {
			t.Errorf("%s: %q %v", command, fake.open["a"], err)
		}
	}
	if _, err := c.List(ctx); err != nil || c.Conversation("a") != "" {
		t.Error("sem hooks, não se sabe a conversa")
	}
	// Sem poder gravar, a sessão abre do mesmo jeito.
	c.Dir = "/dev/null/x"
	c.Reset()
	if _, err := c.Create(ctx, "b", "", nil); err != nil || fake.open["b"] != "claude" {
		t.Errorf("%q %v", fake.open["b"], err)
	}
	fake.err = errors.New("tmux fora")
	if _, err := c.List(ctx); err == nil {
		t.Error("a falha precisa chegar")
	}
	for path, input := range map[string]string{"/dev/null/x/y": "{}", filepath.Join(t.TempDir(), "x"): "lixo"} {
		if RunHook(path, strings.NewReader(input)) == nil {
			t.Errorf("%s deveria falhar", path)
		}
	}
}

func TestSessaoEsperaAVariavelQuePediu(t *testing.T) {
	secret := `PostToolUse {"tool_name":"mcp__remote-agents__request_secret","tool_input":{"name":"STRIPE_KEY"}}`
	if s := feed(secret, secret, "Stop {}"); len(s.Wants) != 1 || s.Wants[0] != "STRIPE_KEY" {
		t.Fatalf("espera: %v", s.Wants)
	}
	if s := feed(secret, "Stop {}", "UserPromptSubmit {}"); s.Wants != nil {
		t.Fatal("uma nova instrução encerra a espera")
	}

	ctx := context.Background()
	c, fake := hooksIn(t.TempDir())
	for _, name := range []string{"a", "b"} {
		if _, err := c.Create(ctx, name, "claude --model opus", nil); err != nil {
			t.Fatal(err)
		}
	}
	notify(t, fake, "PostToolUse", `{"tool_name":"mcp__remote-agents__request_secret","tool_input":{"name":"STRIPE_KEY"}}`)
	if got := c.WaitingFor("STRIPE_KEY"); len(got) != 1 {
		t.Fatalf("quem espera: %v", got)
	}
	if got := c.WaitingFor("OUTRA"); len(got) != 0 {
		t.Fatalf("ninguém espera outra: %v", got)
	}
}
