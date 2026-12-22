package agentd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDiarioGuardaOQueOAgenteFez(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	for input, want := range map[string]string{
		`UserPromptSubmit {"prompt":"Corrija o login\nagora"}`:                                 "prompt  Corrija o login agora",
		`PostToolUse {"tool_name":"Edit","tool_input":{"file_path":"/w/a.go"}}`:                "edit Edit /w/a.go",
		`PostToolUse {"tool_name":"NotebookEdit","tool_input":{"notebook_path":"n.ipynb"}}`:    "edit NotebookEdit n.ipynb",
		`PostToolUse {"tool_name":"Bash","tool_input":{"command":"go test ./...\necho fim"}}`:  "command Bash go test ./...",
		`PostToolUse {"tool_name":"WebSearch","tool_input":{"query":"pgx v5"}}`:                "web WebSearch pgx v5",
		`PostToolUse {"tool_name":"Task","tool_input":{"description":"revisar"}}`:              "subagent Task revisar",
		`PostToolUse {"tool_name":"mcp__remote-agents__report_progress","tool_input":{}}`:      "platform report_progress ",
		`PostToolUseFailure {"tool_name":"Bash","tool_input":{"command":"make"}}`:              "failure Bash make",
		`PostToolUse {"agent_id":"x","tool_name":"Write","tool_input":{"file_path":"b.go"}}`:   "edit Write b.go sub",
		`Stop {"last_assistant_message":"Pronto.\nResumo"}`:                                    "done  Pronto.",
		`StopFailure {"error":"rate_limit"}`:                                                   "error  rate_limit",
		`PostToolUse {"tool_name":"Read","tool_input":{"file_path":"a.go"}}`:                   "",
		`PostToolUse {"agent_id":"x","tool_name":"WebFetch","tool_input":{"url":"https://x"}}`: "",
		`PreToolUse {"tool_name":"Bash","tool_input":{"command":"ls"}}`:                        "",
	} {
		name, body, _ := strings.Cut(input, " ")
		in, _ := decodeHook(strings.NewReader(strings.Replace(body, "{", `{"hook_event_name":"`+name+`",`, 1)))
		a, ok := in.activity(now)
		got := ""
		if ok {
			got = a.Kind + " " + a.Tool + " " + cleanDetail(a.Detail)
			if a.Subagent {
				got += " sub"
			}
		}
		if got != want {
			t.Errorf("%s: %q, esperado %q", input, got, want)
		}
	}
	long := cleanDetail(strings.Repeat("á", maxJournalDetail+10) + "\x1b[31m")
	if n := len([]rune(long)); n != maxJournalDetail || !strings.HasSuffix(long, "…") {
		t.Fatalf("corte: %d %q", n, long[len(long)-8:])
	}
}

func TestDiarioDasSessoesSobreviveAoReinicio(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	c, fake := hooksIn(dir)
	if _, err := c.Create(ctx, "a", "claude --model x", nil); err != nil {
		t.Fatal(err)
	}
	notify(t, fake, "UserPromptSubmit", `{"prompt":"Corrija o login"}`)
	notify(t, fake, "PostToolUse", `{"tool_name":"Edit","tool_input":{"file_path":"a.go"}}`)
	got := c.Activity()
	if len(got) != 2 || got[0].Kind != ActivityPrompt || got[1].Detail != "a.go" || got[1].Session != "a" {
		t.Fatalf("diário: %+v", got)
	}

	// Lixo que o agente pôs no diário não passa; o diário cheio vira o .1.
	log := c.files["a"] + ".log"
	f, _ := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = f.WriteString("não é json\n{\"kind\":\"rm -rf\",\"at\":\"2026-01-01T00:00:00Z\"}\n{\"kind\":\"edit\"}\n")
	f.Close()
	if n := len(c.Activity()); n != 2 {
		t.Fatalf("linhas inválidas ficam de fora: %d", n)
	}
	if err := os.WriteFile(log, []byte(strings.Repeat("x", maxJournalFile+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := appendJournal(log, Activity{At: time.Now(), Kind: ActivityDone, Detail: "fim"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(log + ".1"); err != nil {
		t.Fatalf("diário cheio vira o anterior: %v", err)
	}

	// A sandbox volta: os avisos recomeçam, o diário fica.
	c2, _ := hooksIn(dir)
	got = c2.Activity()
	if len(got) != 1 || got[0].Detail != "fim" || got[0].Session != "" {
		t.Fatalf("depois do reinício: %+v", got)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "avisos", "*.json")); len(files) != 0 {
		t.Fatalf("os avisos da execução anterior saem: %v", files)
	}
	if err := appendJournal(filepath.Join(dir, "nao-existe", "x.log"), Activity{Kind: ActivityDone}); err == nil {
		t.Fatal("pasta ausente deveria falhar")
	}
}
