package claudecode

import (
	"maps"
	"strings"
	"testing"
)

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

func TestContaDoLogin(t *testing.T) {
	const org, person = "1ab9a1b3-16bf-43b3-bc1d-884dc9c1b5d2", "2ab9a1b3-16bf-43b3-bc1d-884dc9c1b5d2"
	for login, want := range map[string]map[string]string{
		`{"claudeAiOauth":{"accountUuid":"` + person + `","organizationUuid":"` + org + `"}}`: {"accountUuid": person, "organizationUuid": org},
		// O arquivo é de todas as sandboxes da pessoa: o que não é um id não passa.
		`{"claudeAiOauth":{"accountUuid":"x\"y","organizationUuid":"` + org + `"}}`: {"organizationUuid": org},
		`{"claudeAiOauth":{"organizationUuid":"` + org + `\n"}}`:                    nil,
		`{"claudeAiOauth":{"accountUuid":"` + person + `"}}`:                        nil,
		`{"claudeAiOauth":{"organizationUuid":7}}`:                                  nil,
		// O JavaScript diferencia a caixa das chaves e o Go não: na dúvida, ninguém é reconhecido.
		`{"claudeAiOauth":{"organizationUuid":"` + org + `"},"claudeaioauth":null}`:                                  nil,
		`{"claudeAiOauth":{"organizationUuid":"` + org + `","organizationuuid":"` + person + `"}}`:                   nil,
		`{"claudeAiOauth":{"organizationUuid":"` + org + `","\u006frganizationUuid":"` + person + `"}}`:              nil,
		`{"claudeAiOauth":{"organizationUuid":"` + org + `"},"claudeAiOauth":{"organizationUuid":"` + person + `"}}`: nil,
		`{"claudeAiOauth":{"organizationUUID":"` + org + `"}}`:                                                       nil,
		`{"claudeAiOauth":{"organizationUuid":"` + org + `"}} {}`:                                                    nil,
		`{}`: nil,
		``:   nil,
	} {
		if got := Account([]byte(login)); !maps.Equal(got, want) {
			t.Errorf("%s: %v, esperado %v", login, got, want)
		}
	}
}

// A conta que não se reconhece não passa por falta de login: isso ligaria a sandbox.
func TestLoginQueNaoSeReconheceNaoPassaPorNenhum(t *testing.T) {
	const org, person = "1ab9a1b3-16bf-43b3-bc1d-884dc9c1b5d2", "2ab9a1b3-16bf-43b3-bc1d-884dc9c1b5d2"
	inside := `{"organizationUuid":"` + strings.ToUpper(org) + `","accountUuid":"` + person + `"}`
	for login, want := range map[string]struct {
		account string
		found   bool
	}{
		`{"claudeAiOauth":` + inside + `}`:                                                         {org + "/" + person, true},
		`{"claudeAiOauth":` + inside + `,"mcpOAuth":{"a":1,"A":2}}`:                                {org + "/" + person, true},
		`{"claudeAiOauth":` + inside + `,"claudeaioauth":null}`:                                    {"", true},
		`{"claudeaioauth":null,"claudeAiOauth":` + inside + `}`:                                    {"", true},
		`{"claudeAiOauth":null,"claudeAiOauth":` + inside + `}`:                                    {"", true},
		`{"claudeaioauth":` + inside + `}`:                                                         {"", true},
		`{"claudeAiOauth":{"organizationUuid":"` + org + `","organizationuuid":"` + person + `"}}`: {"", true},
		`{"claudeAiOauth":[]}`:                                                                     {"", true},
		`[]`:                                                                                       {"", true},
		`{`:                                                                                        {"", true},
		`{"claudeAiOauth":null}`:                                                                   {"", false},
		`{"mcpOAuth":{}}`:                                                                          {"", false},
	} {
		if account, found := LoginAccount([]byte(login)); account != want.account || found != want.found {
			t.Errorf("%s: %q %v", login, account, found)
		}
	}
}

func TestMesmaContaComOuSemAPessoa(t *testing.T) {
	for _, c := range []struct {
		known, seen, want string
		same              bool
	}{
		{"o1", "o1", "o1", true}, {"", "", "", true},
		{"o1", "o1/ana", "o1/ana", true}, {"o1/ana", "o1", "o1/ana", true},
		{"o1/ana", "o1/bia", "", false}, {"o1", "o2", "", false}, {"o1/ana", "o2", "", false}, {"", "o1", "", false}, {"o1", "", "", false},
	} {
		if got, same := SameAccount(c.known, c.seen); got != c.want || same != c.same {
			t.Errorf("%q e %q: %q %v", c.known, c.seen, got, same)
		}
	}
}
