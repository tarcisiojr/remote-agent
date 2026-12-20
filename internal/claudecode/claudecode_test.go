package claudecode

import "testing"

func TestMontaALinhaDeComando(t *testing.T) {
	for got, want := range map[string]string{
		Command(ModeDefault, "", "x"):                             "claude $'x'",
		Command("inventado", "", "x"):                             "claude $'x'",
		Command(ModeBypass, NewConversation("c1"), "faça"):        "claude --session-id=c1 --permission-mode bypassPermissions $'faça'",
		Command(ModeDefault, Resume("c1"), "x"):                   "claude --resume=c1 $'x'",
		WithPrompt("claude", "a'b\\c\nd\te"):                      `claude $'a\'b\\c\nd\te'`,
		WithOption("  claude --model opus $'oi'", "--settings=x"): "claude --settings=x --model opus $'oi'",
		WithoutPrompt("claude --model opus $'diga $'isto'"):       "claude --model opus",
		Attach("e7be4f3b"):                                        "claude attach e7be4f3b",
		Quote("d'água"):                                           `'d'\''água'`,
	} {
		if got != want {
			t.Errorf("%s, esperado %s", got, want)
		}
	}
}

func TestReconheceOComando(t *testing.T) {
	for command, want := range map[string]struct{ is, starts, autonomous bool }{
		"":                  {},
		"codex":             {},
		"claude-outro":      {},
		"claude":            {is: true, starts: true},
		"claude attach abc": {is: true},
		"claude --permission-mode  bypassPermissions $'x'":       {is: true, starts: true, autonomous: true},
		"claude $'use --permission-mode bypassPermissions aqui'": {is: true, starts: true},
	} {
		if Is(command) != want.is || Starts(command) != want.starts || Autonomous(command) != want.autonomous {
			t.Errorf("%q: %v %v %v", command, Is(command), Starts(command), Autonomous(command))
		}
	}
}
