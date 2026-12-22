package agentd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Cada caso roda no git da sessão e no de verdade, a partir do mesmo ponto: o
// código de saída e a mensagem têm de ser os mesmos, fora a marca.
func TestCommitSegueOGitDeVerdade(t *testing.T) {
	tmp := t.TempDir()
	write := func(name, text string, mode os.FileMode) string {
		path := filepath.Join(tmp, name)
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	empty, full := write("vazio", "\n \n", 0o600), write("cheio", "feat: do arquivo\n", 0o600)
	model := write("modelo", "tipo: descreva\n# ajuda\n", 0o600)
	types := write("editor.sh", "#!/bin/sh\n{ echo 'feat: do editor'; cat \"$1\"; } > \"$1.n\"; mv \"$1.n\" \"$1\"\n", 0o700)
	clears := write("limpa.sh", "#!/bin/sh\n: > \"$1\"\n", 0o700)
	fails := write("falha.sh", "#!/bin/sh\nexit 3\n", 0o700)
	aliases := map[string]string{
		"cm": "commit -m", "cam": "commit -am", "fixo": `commit -m "feat: com \"aspas\"" -m 'outro  texto'`,
		"wip": "cm", "status": "commit -m", "aberto": `commit -m "sem fim`, "arq": "commit --file",
	}
	for _, tt := range []struct {
		name, stdin, editor string
		args                []string
		marked              bool
	}{
		{name: "apelido com -m", args: []string{"cm", "feat: x"}, marked: true},
		{name: "apelido com -am", args: []string{"cam", "feat: x"}, marked: true},
		{name: "apelido com aspas", args: []string{"fixo"}, marked: true},
		{name: "apelido de apelido", args: []string{"wip", "feat: x"}, marked: true},
		{name: "apelido com --file", args: []string{"arq", full}, marked: true},
		{name: "apelido que o git ignora", args: []string{"status", "-s"}},
		{name: "apelido malformado", args: []string{"aberto"}},
		{name: "-m vazio", args: []string{"commit", "-m", ""}},
		{name: "-m em branco", args: []string{"commit", "-m", " ", "--message=\n"}},
		{name: "-m vazio aceito", args: []string{"commit", "--allow-empty-message", "-m", ""}},
		{name: "-m sem valor", args: []string{"commit", "-m"}},
		{name: "-m colado", args: []string{"commit", "-qmfeat: x"}, marked: true},
		{name: "--mess abreviado", args: []string{"commit", "--mess", "feat: x"}, marked: true},
		{name: "começa com cerquilha", args: []string{"commit", "-m", "#12 corrige"}, marked: true},
		{name: "só comentário, com strip", args: []string{"commit", "--cleanup=strip", "-m", "# nada"}},
		{name: "arquivo vazio", args: []string{"commit", "-F", empty}},
		{name: "arquivo inexistente", args: []string{"commit", "-F", empty + "x"}},
		{name: "entrada vazia", args: []string{"commit", "-F", "-"}},
		{name: "entrada", stdin: "feat: x\n\ncorpo\n", args: []string{"commit", "-F", "-"}, marked: true},
		{name: "pipe", stdin: "feat: x\n", args: []string{"commit", "-F", "/dev/stdin"}, marked: true},
		{name: "sem mensagem nem editor", args: []string{"commit", "--no-edit"}},
		{name: "de outro commit", args: []string{"commit", "-C", "HEAD"}, marked: true},
		{name: "amend", args: []string{"commit", "--amend", "--no-edit"}, marked: true},
		{name: "assinado", args: []string{"commit", "-s", "-m", "feat: x"}, marked: true},
		{name: "fixup", args: []string{"commit", "--fixup=HEAD"}, marked: true},
		{name: "editor fechado vazio", editor: "true", args: []string{"commit"}},
		{name: "editor nulo", editor: ":", args: []string{"commit"}},
		{name: "editor fechado vazio, com o diff", editor: "true", args: []string{"commit", "-v"}},
		{name: "editor que apaga tudo", editor: clears, args: []string{"commit", "-e", "-m", "feat: x"}},
		{name: "editor que escreve", editor: types, args: []string{"commit"}, marked: true},
		{name: "editor que falha", editor: fails, args: []string{"commit"}},
		{name: "editor depois do -m", editor: "true", args: []string{"commit", "-em", "feat: x"}, marked: true},
		{name: "modelo intocado", editor: "true", args: []string{"commit", "-t", model}},
		{name: "modelo da configuração", editor: "true", args: []string{"-c", "commit.template=" + model, "commit"}},
		{name: "modelo preenchido", editor: types, args: []string{"commit", "-t", model}, marked: true},
		{name: "comentário de duas letras", editor: "true", args: []string{"-c", "core.commentString=//", "commit"}},
		{name: "cerquilha trocada", editor: "true", args: []string{"-c", "core.commentChar=;", "commit"}},
		{name: "ajuda", args: []string{"commit", "-h"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := newSandboxGit(t)
			for alias, value := range aliases {
				g.person("config", "alias."+alias, value)
			}
			g.change("a")
			g.person("commit", "-m", "feat: base")
			base := g.person("rev-parse", "HEAD")
			editor := []string{"GIT_EDITOR=" + tt.editor}
			if tt.editor == "" {
				editor = nil
			}
			one := func(env []string) (code int, message string) {
				g.person("reset", "-q", "--hard", base)
				g.change("a")
				_, err := g.run(append(slices.Clone(env), editor...), tt.stdin, tt.args...)
				if err != nil {
					code = exitCode(err)
				}
				if g.person("rev-parse", "HEAD") == base {
					return code, "(nenhum commit)"
				}
				return code, g.message("HEAD")
			}
			wantCode, want := one(g.shell)
			if tt.marked {
				sep := "\n\n"
				if strings.Contains(want, "Signed-off-by") {
					sep = "\n"
				}
				want += sep + strings.Join(autonomous, "\n")
			}
			if code, got := one(g.session); code != wantCode || got != want {
				t.Errorf("saída %d %q\no git de verdade: %d %q", code, got, wantCode, want)
			}
		})
	}
}

// Quem refaz o commit de outra sessão troca a marca dela pela sua, sem mexer no
// que a pessoa escreveu.
func TestAmendDeOutraSessaoTrocaAMarca(t *testing.T) {
	assisted := []string{"Agent: OpenCode", "Agent-Mode: assisted"}
	const person = "feat: a\n\nVeja Agent-Mode: assisted no guia.\n\nCo-Authored-By: Bot <bot@example.com>\nAuthorized-By: Direção\n"
	for name, args := range map[string][]string{
		"sem editar":  {"commit", "--amend", "--no-edit"},
		"no editor":   {"commit", "--amend"},
		"mensagem":    {"commit", "--amend", "-m"},
		"por arquivo": {"commit", "--amend", "-F", "-"},
	} {
		g := newSandboxGit(t)
		// A marca de uma tarefa com a conta do time diz também quem pediu.
		if err := g.marks.Set("s1", append(slices.Clone(autonomous), "Requested-By: bia")); err != nil {
			t.Fatal(err)
		}
		g.change("a")
		g.agent("commit", "-m", person)
		if err := g.marks.Set("s1", assisted); err != nil {
			t.Fatal(err)
		}
		old := g.message("HEAD")
		if !strings.Contains(old, "Requested-By: bia") {
			t.Fatal(old)
		}
		if name == "mensagem" {
			args = append(args, old)
		}
		g.must(g.session, old, args...)
		if got, want := g.message("HEAD"), person+strings.Join(assisted, "\n"); got != want {
			t.Errorf("%s:\n%s\n--- esperado\n%s", name, got, want)
		}
		if author := g.person("log", "-1", "--format=%an"); author != "Ana" {
			t.Errorf("%s: autor %q", name, author)
		}
	}
}

// Um gancho que faz outro commit não prende o editor em si mesmo.
func TestEditorDentroDeUmGancho(t *testing.T) {
	g := newSandboxGit(t)
	hook := filepath.Join(g.dir, ".git/hooks/post-commit")
	_ = os.MkdirAll(filepath.Dir(hook), 0o700)
	if err := os.WriteFile(hook, []byte("#!/bin/sh\n[ -e .git/feito ] && exit 0\ntouch .git/feito\nPATH=\"$AGENTD_GIT_BIN:$PATH\" git commit --amend -e\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	editor := filepath.Join(t.TempDir(), "e.sh")
	_ = os.WriteFile(editor, []byte("#!/bin/sh\nsed 's/^feat/fix/;/^$/!b' \"$1\" > \"$1.n\"; mv \"$1.n\" \"$1\"\n{ echo; } >> \"$1\"\n[ -s \"$1\" ]\n"), 0o700)
	g.change("a")
	g.must(append(slices.Clone(g.session), "GIT_EDITOR="+editor), "", "commit", "-e", "-m", "feat: a")
	g.wantMarked("gancho", "fix: a")
}

func TestEditorSemEstado(t *testing.T) {
	for _, state := range []string{"", "{", "{}"} {
		t.Setenv(editorStateEnv, state)
		if RunEditor("x") != 1 {
			t.Errorf("%q", state)
		}
	}
	t.Setenv(editorStateEnv, `{"editor":"true"}`)
	if RunEditor(filepath.Join(t.TempDir(), "nenhum")) != 1 {
		t.Error("arquivo inexistente")
	}
}
