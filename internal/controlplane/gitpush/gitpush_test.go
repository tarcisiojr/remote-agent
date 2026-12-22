package gitpush

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
)

var (
	a, b, zero = strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("0", 40)
	errNet     = errors.New("conexão caiu")
)

func TestLerOPush(t *testing.T) {
	first := pkt(a + " " + b + " refs/heads/main\x00 report-status side-band-64k agent=git/2.39")
	options := pkt(a+" "+b+" refs/heads/main\x00 report-status push-options") + "0000"
	big := first + strings.Repeat(pkt(zero+" "+b+" refs/heads/x"), 1000)
	main := "main " + a + ".." + b
	for name, c := range map[string]struct {
		body, want string // want é o começo da descrição
		err        error
	}{
		"um branch":          {first + "0000PACK...", main, nil},
		"existente primeiro": {pkt(zero+" "+b+" refs/heads/agent/x\x00") + pkt(a+" "+zero+" refs/tags/v1\n") + "0000", "refs/tags/v1 " + a + "..nenhum, agent/x nenhum.." + b, nil},
		"clone raso":         {pkt("shallow "+a) + first + "0000", main, nil},
		"sha256":             {pkt(strings.Repeat("a", 64)+" "+strings.Repeat("b", 64)+" refs/heads/main\x00") + "0000", "main " + strings.Repeat("a", 64), nil},
		"teste do git":       {"0000", "", nil},
		"vazio":              {"", "(não foi possível", ErrUnknown},
		"assinado":           {pkt("push-cert\x00 report-status") + "0000", "(não foi possível", ErrUnknown},
		"lixo":               {"zzzzlixo", "", ErrUnknown},
		"tamanho impossível": {"0003", "", ErrUnknown},
		"cortado":            {first + "00ff" + a, main + " (não foi possível", ErrUnknown},
		"grande demais":      {big, main, ErrTooLong},
		"opções":             {options + pkt("ci.skip") + pkt("Merge_Request.create\n") + pkt("merge_request.title=segredo") + pkt("mr.create") + pkt("merge_request.create") + "0000PACK", main + ` opções: "ci.skip", "Merge_Request.create", "merge_request.title", "mr.create", "merge_request.create"`, nil},
		"opções demais":      {options + strings.Repeat(pkt("ci.variable="+a), 2000), main + " (lista cortada", ErrTooLong},
	} {
		// O corpo segue inteiro, byte a byte, tenha dado para ler ou não.
		push, rest, err := Read(iotest.HalfReader(strings.NewReader(c.body)))
		if got := push.Describe(err); !errors.Is(err, c.err) || !strings.HasPrefix(got, c.want) || strings.Contains(got, "segredo") {
			t.Errorf("%s: %q %v", name, got, err)
		}
		if got, err := io.ReadAll(rest); err != nil || string(got) != c.body {
			t.Errorf("%s: o corpo mudou (%d de %d bytes, %v)", name, len(got), len(c.body), err)
		}
	}
	// A falha da rede aparece a quem repassa o corpo.
	_, rest, err := Read(io.MultiReader(strings.NewReader(first), iotest.ErrReader(errNet)))
	if got, readErr := io.ReadAll(rest); !errors.Is(err, ErrUnknown) || !errors.Is(readErr, errNet) || string(got) != first {
		t.Errorf("%v %v", err, readErr)
	}
}

// Muitos branches novos não escondem o que já existia, e o corte é dito.
func TestPushDeMuitosBranches(t *testing.T) {
	var body strings.Builder
	for i := range 30 {
		body.WriteString(pkt(fmt.Sprintf("%s %s refs/heads/novo-%d", zero, b, i)))
	}
	push, _, err := Read(strings.NewReader(body.String() + pkt(a+" "+b+" refs/heads/main") + "0000"))
	if got := push.Describe(err); !strings.HasPrefix(got, "main "+a+".."+b+", novo-0 ") || strings.Count(got, "novo-") != 30 {
		t.Errorf("%s", got)
	}
	push, _, err = Read(strings.NewReader(strings.Repeat(body.String(), 30)))
	if got := push.Describe(err); !strings.HasSuffix(got, "(lista cortada: o push tem mais do que se registra)") || strings.Count(got, "novo-") < 400 {
		t.Errorf("%d nomes, %v", strings.Count(got, "novo-"), err)
	}
}

// As opções que o git de verdade aceita têm de ser as que Read vê: uma que só ele
// visse passaria pela recusa das tarefas.
func TestOpcoesComoOGitDeVerdade(t *testing.T) {
	dir := t.TempDir()
	git := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir, cmd.Stdin = dir, strings.NewReader(stdin)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@x.com", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@x.com")
		out, _ := cmd.CombinedOutput() // o git também recusa: quem decide é o gancho
		return strings.TrimSpace(string(out))
	}
	git("", "init", "-q", "--bare")
	git("", "config", "receive.advertisePushOptions", "true")
	seen := filepath.Join(dir, "visto")
	hook := "#!/bin/sh\nprintf %s \"$GIT_PUSH_OPTION_0\" > '" + seen + "'\n"
	if err := errors.Join(os.MkdirAll(filepath.Join(dir, "hooks"), 0o700), os.WriteFile(filepath.Join(dir, "hooks", "pre-receive"), []byte(hook), 0o700)); err != nil {
		t.Fatal(err)
	}
	head := git("", "commit-tree", "-m", "x", git("", "mktree"))
	// Apagar um branch não leva objetos: o corpo é só o que Read lê.
	del := func(ref, caps string) string { return pkt(head + " " + zero + " refs/heads/" + ref + caps) }
	const option = "merge_request.create"
	for name, c := range map[string]struct {
		commands string
		accepted bool // o git lê a opção
	}{
		"como o git manda":      {del("um", "\x00 report-status push-options"), true},
		"com valor":             {del("um", "\x00 report-status push-options=1"), true},
		"na segunda linha":      {del("um", "\x00 report-status") + del("dois", "\x00push-options"), true},
		"na segunda, com valor": {del("um", "") + del("dois", "\x00 push-options=1"), true},
		"antes de outro NUL":    {del("um", "\x00push-options\x00x"), true},
		"depois de outro NUL":   {del("um", "\x00report-status\x00push-options"), false},
		"outro nome":            {del("um", "\x00report-status push-options-x"), false},
		"sem a capacidade":      {del("um", "\x00report-status"), false},
	} {
		git("", "update-ref", "refs/heads/um", head)
		git("", "update-ref", "refs/heads/dois", head)
		_ = os.Remove(seen)
		body := c.commands + "0000" + pkt(option) + "0000"
		out := git(body, "receive-pack", "--stateless-rpc", dir)
		got, _ := os.ReadFile(seen)
		if (string(got) == option) != c.accepted {
			t.Errorf("%s: o git leu %q\n%s", name, got, out)
		}
		push, _, err := Read(strings.NewReader(body))
		if (len(push.NotForTasks()) > 0) != c.accepted || err != nil {
			t.Errorf("%s: %q %v", name, push.Options, err)
		}
	}
}

// Só a lista passa, letra por letra: o GitLab aceita os nomes com pontos e
// espaços em volta, e outro servidor pode aceitar mais.
func TestOpcoesNumaTarefa(t *testing.T) {
	for option, want := range map[string]string{
		"ci.skip":                             "",
		"ci.skip=1":                           `"ci.skip"`,
		".ci.skip":                            `".ci.skip"`,
		"ci.skip\nmerge_request.create":       `"ci.skip\nmerge_request.create"`,
		"ci.variable=TOKEN=segredo":           `"ci.variable"`,
		"ci.input=ambiente=segredo":           `"ci.input"`,
		"merge_request.create":                `"merge_request.create"`,
		".merge_request.create":               `".merge_request.create"`,
		"merge_request .create":               `"merge_request .create"`,
		"mr .merge_when_pipeline_succeeds":    `"mr .merge_when_pipeline_succeeds"`,
		"..mr\t.target=main":                  `"..mr\t.target"`,
		"desconhecida":                        `"desconhecida"`,
		"":                                    `""`,
		strings.Repeat("é", 100) + "=segredo": strconv.Quote(strings.Repeat("é", 60)),
	} {
		push := Push{Options: []string{"ci.skip", option, option}}
		if got := strings.Join(push.NotForTasks(), ", "); got != want {
			t.Errorf("%q: %s, esperado %s", option, got, want)
		}
	}
}

func TestRecusar(t *testing.T) {
	updates := []Update{{Ref: "refs/heads/x"}}
	report := pkt("unpack ok\n") + pkt("ng refs/heads/x não\n") + "0000"
	for name, c := range map[string]struct {
		push Push
		want string
	}{
		"simples":         {Push{Updates: updates, caps: []string{"report-status"}}, report},
		"com canais":      {Push{Updates: updates, caps: []string{"report-status-v2", "side-band-64k"}}, pkt("\x01"+report) + "0000"},
		"sem relatório":   {Push{Updates: updates}, ""},
		"sem os branches": {Push{caps: []string{"report-status"}}, ""},
	} {
		if got, ok := c.push.Refuse("não"); got != c.want || ok != (c.want != "") {
			t.Errorf("%s: %q", name, got)
		}
	}
}
