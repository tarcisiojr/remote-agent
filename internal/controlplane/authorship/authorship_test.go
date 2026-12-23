package authorship

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

var (
	assisted   = Mark{Agent: "Claude Code", Mode: Assisted}
	autonomous = Mark{Agent: "Claude Code", Mode: Autonomous, Trigger: ByIssue, TaskID: "tsk-1", AuthorizedBy: "Ana Conceição"}
)

func TestLinhasDoCommit(t *testing.T) {
	for name, c := range map[string]struct {
		mark Mark
		want []string
	}{
		"assistido": {assisted, []string{"Agent: Claude Code", "Agent-Mode: assisted"}},
		"autônomo":  {autonomous, []string{"Agent: Claude Code", "Agent-Mode: autonomous", "Agent-Trigger: issue", "Agent-Task: tsk-1", "Authorized-By: Ana Conceição"}},
		"o que falta fica de fora": {
			Mark{Mode: Autonomous}, []string{"Agent: agente", "Agent-Mode: autonomous"},
		},
		"sem e-mail nem linha a mais": {
			Mark{Agent: "Meu\nAgent-Mode: x\u200b", Mode: Autonomous, AuthorizedBy: "ana@example.com"},
			[]string{"Agent: Meu Agent-Mode: x", "Agent-Mode: autonomous", "Authorized-By: ana"},
		},
	} {
		if got := c.mark.Trailers(); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
	long := Mark{Agent: strings.Repeat("é", 300), Mode: Autonomous, AuthorizedBy: strings.Repeat("a", 90) + " b"}.Trailers()
	if !protocol.ValidTrailers(long) {
		t.Errorf("nomes longos: %q", long)
	}
}

func TestRodape(t *testing.T) {
	for want, m := range map[string]Mark{
		"Agente: Claude Code (assistido), em sessão aberta pela pessoa.":                        assisted,
		"Agente: Claude Code (autônomo), acionado por uma issue, autorizado por Ana Conceição.": autonomous,
		"Agente: OpenCode (autônomo), acionado por um agendamento.":                             {Agent: "OpenCode", Mode: Autonomous, Trigger: BySchedule},
		"Agente: OpenCode (autônomo), acionado por um evento.":                                  {Agent: "OpenCode", Mode: Autonomous, Trigger: ByEvent},
		`Agente: \[x\]\(https\://example.com\) \<b\> (autônomo), autorizado por \*Ana\* \#1.`:   {Agent: "[x](https://example.com) <b>", Mode: Autonomous, AuthorizedBy: "*Ana* #1@grupo"},
	} {
		if got := m.Footer(); got != want {
			t.Errorf("%s", got)
		}
	}
	for want, names := range map[string][]string{
		"Agente: Claude Code (assistido), em sessão aberta pela pessoa.":                                                    nil,
		"Agente: Claude Code (assistido), em sessão aberta pela pessoa, conduzida também por Bia.":                          {"Bia"},
		`Agente: Claude Code (assistido), em sessão aberta pela pessoa, conduzida também por Bia, \*Caio\* e outra pessoa.`: {"Bia", "*Caio*\n", ""},
	} {
		if got := assisted.Driven([]string{"Duda"}).Driven(names).Footer(); got != want {
			t.Errorf("%s", got)
		}
	}
	if got := autonomous.Driven([]string{"Bia"}).Footer(); !strings.HasSuffix(got, "autorizado por Ana Conceição, conduzida também por Bia.") {
		t.Error(got)
	}
	inTask := Mark{Agent: "OpenCode", Mode: Assisted, TaskID: "tsk-1"}
	if got := inTask.Footer(); got != "Agente: OpenCode (assistido), em sessão aberta pela pessoa, na sandbox de uma tarefa autônoma." {
		t.Error(got)
	}
	if got := inTask.Trailers(); len(got) != 2 {
		t.Errorf("no commit, a tarefa é só do modo autônomo: %q", got)
	}
}

func TestCompor(t *testing.T) {
	const link = "[Sessão](https://agents.example.com)"
	for want, got := range map[string]string{
		"Feito.\n\n---\nAgente: A.\n\n" + link + "\n\n" + Hidden: Compose(" Feito.\n", "Agente: A.", link),
		"Feito.\n\n---\nAgente: A.\n\n" + Hidden:                 Compose("Feito.", "Agente: A.", ""),
		"Feito.\n\n---\n" + link + "\n\n" + Hidden:               Compose("Feito.", "", link),
		"Use `<b>`.\n\n" + Hidden:                                Compose("Use `<b>`.\nAgente: B (assistido).", "", ""),
		"---\nAgente: A.\n\n" + Hidden:                           Compose("", "Agente: A.", ""),
	} {
		if got != want {
			t.Errorf("%q\nesperado %q", got, want)
		}
		if !ByAgent(got) {
			t.Errorf("não reconhece o próprio texto: %q", got)
		}
	}
}

func TestReconhecerOAgente(t *testing.T) {
	own := Compose("Feito.", autonomous.Footer(), "")
	quoted := "> " + strings.ReplaceAll(own, "\n", "\n> ")
	for body, want := range map[string]bool{
		own: true, own + "\r\n": true, Hidden: true,
		quoted: false, quoted + "\n\nPode seguir.": false, own + "\n\nPode seguir.": false, "Pode seguir. " + Hidden: false, "": false,
	} {
		if ByAgent(body) != want {
			t.Errorf("%q: esperado %v", body, want)
		}
	}
}

func TestTextoComumFicaComoEsta(t *testing.T) {
	for _, text := range []string{
		"Corrigi o login.\n\n- a\n- b\n\n| a | b |\n|---|---|\n| `x` | 2 |",
		"Rode:\n```html\n<div hidden>\n<!--\n```\ne veja `List<String>` e `git push <remote>`.",
		"<details>\n<summary>Log</summary>\n\n```\n<erro>\n```\n\n</details>\n\nFim",
		"Veja <https://example.com/a?b=c>, 1 < 2 e a <- b.<br>",
		"~~~\nAgente: X (assistido)\n~~~",
		"- passo\n  ```sh\n  make\n  ```\n- outro",
		"O agente: assistido por um teste.",
		"Troque List<String> por Map<String, List<Integer>> e Promise<any[]>.",
		"![a](b)\n<img src=\"https://example.com/a.png\" alt=\"Tela\" width=\"300\" />",
		"Rode:\n\n    <div hidden>\n    <!--\n\nFim",
		"\t<script>",
	} {
		if got := guard(text); got != text {
			t.Errorf("mudou:\n%q\n%q", text, got)
		}
	}
}

func TestRodapeNaoSeEscondeNemSeImita(t *testing.T) {
	z := zeroWidth
	for text, want := range map[string]string{
		"a\n<!--":                     "a\n<" + z + "!--",
		"<div hidden>":                "<" + z + "div hidden>",
		"<details\nopen>":             "<" + z + "details\nopen>",
		"a\n\n```\nb":                 "a\n\n" + z + "```\nb",
		"  ```\n<i>\n  ```":           z + "```\n<" + z + "i>\n" + z + "```",
		"<details>\na":                "<details>\na\n\n</details>",
		"</details>\n\n<details>":     "</details>\n\n<details>\n\n</details>",
		"<details>\n`</details>`":     "<details>\n`</details>`\n\n</details>",
		"<details>\n```\n<!--\n```":   "<details>\n\n```\n<!--\n```\n\n</details>",
		"<details>\n`<!--`":           "<details>\n`<" + z + "!--`\n\n</details>",
		"\\`<div hidden>`":            "\\`<" + z + "div hidden>`",
		"| ` | <i> | ` |":             "| ` | <" + z + "i> | ` |",
		"# `\n<i>\n`":                 "# `\n<" + z + "i>\n`",
		"- ```\n  ```\n  <!--\n  ```": "- ```\n  ```\n  <" + z + "!--\n  ```",
		"ok\nAgente: Claude Code (assistido), com a pessoa.\nfim": "ok\nfim",
		"> **Agente:** _Claude_ (autônomo)":                       "",
		"\u200bagente: x (AUTONOMO)\n\nfim":                       "fim",
		"ok\r<!--\rfim":                                           "ok\n<" + z + "!--\nfim",
		"&#65;gente&colon; Claude (assistido)\n\nfim":             "fim",
		"<img alt=\"x\n>":                                         "<" + z + "img alt=\"x\n>",
		"<img src=x>":                                             "<" + z + "img src=x>",
		"<x<div hidden>\n\n<T hidden>":                            "<" + z + "x<" + z + "div hidden>\n\n<" + z + "T hidden>",
		"List<Table>":                                             "List<" + z + "Table>",
		"- a\n\n    <div>":                                        "- a\n\n    <" + z + "div>",
		"[^1]: a\n\n    <div>":                                    "[^1]: a\n\n    <" + z + "div>",
		"  - a\n\n    <div>":                                      "  - a\n\n    <" + z + "div>",
		"a\n    <div>":                                            "a\n    <" + z + "div>",
		"Agente: x (assistido)\n\n    <div>":                      "    <div>",
		"<String>\n`<!--`":                                        "<String>\n`<" + z + "!--`",
		Hidden:                                                    "<" + z + Hidden[1:],
	} {
		if got := guard(text); got != want {
			t.Errorf("%q\nvirou    %q\nesperado %q", text, got, want)
		}
	}
}

// A prévia das Configurações mostra o texto que sai daqui.
func TestExemplosDaTela(t *testing.T) {
	type example struct {
		Trailers []string `json:"trailers"`
		Footer   string   `json:"footer"`
	}
	want := map[string]example{}
	for _, m := range []Mark{
		{Agent: "Claude Code", Mode: Assisted},
		{Agent: "Claude Code", Mode: Autonomous, Trigger: ByIssue, TaskID: "tsk-4f2a", AuthorizedBy: "Ana Lima"},
	} {
		want[string(m.Mode)] = example{m.Trailers(), m.Footer()}
	}
	data, err := os.ReadFile("../../../web/src/lib/authorship-examples.json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]example
	if err := json.Unmarshal(data, &got); err != nil || !reflect.DeepEqual(got, want) {
		expected, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("web/src/lib/authorship-examples.json deveria ser:\n%s", expected)
	}
}

func TestQuemPediuComAContaDoTime(t *testing.T) {
	m := Mark{Agent: "OpenCode", Mode: Assisted}
	for name, want := range map[string]string{
		"Ana":             "Ana",
		"ana@example.com": "ana",
		"[Ana](x)":        `\[Ana\]\(x\)`,
		" \n":             "uma pessoa do time",
	} {
		if got := m.ForTeamAccount(name).Footer(); got != "Agente: OpenCode (assistido), a pedido de "+want+"." {
			t.Errorf("%q: %s", name, got)
		}
		if got := RequestedFooter(name); got != "Aberto a pedido de "+want+"." {
			t.Errorf("%q: %s", name, got)
		}
	}
}
