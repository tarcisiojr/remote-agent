package agentd

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"remote-agents/internal/protocol"
)

// cloned monta um clone limpo e apaga o servidor: nenhuma resposta depende dele.
func cloned(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	upstream, dir := filepath.Join(root, "upstream"), filepath.Join(root, "work")
	gitIn(t, root, "init", "-q", "-b", "main", upstream)
	write(t, filepath.Join(upstream, "a.txt"), "a\n")
	gitIn(t, upstream, "add", ".")
	gitIn(t, upstream, "commit", "-q", "-m", "início")
	gitIn(t, root, "clone", "-q", upstream, dir)
	if err := os.RemoveAll(upstream); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestOQueNaoFoiEnviado(t *testing.T) {
	mkdir := func(t *testing.T, path string) {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(t *testing.T, dir string) {
		write(t, filepath.Join(dir, "a.txt"), "b\n")
		gitIn(t, dir, "commit", "-q", "-am", "muda")
	}
	for name, c := range map[string]struct {
		change func(t *testing.T, dir string)
		want   protocol.Unsent
	}{
		"limpo": {func(*testing.T, string) {}, protocol.Unsent{}},
		"só as ferramentas da plataforma": {func(t *testing.T, dir string) {
			mkdir(t, filepath.Join(dir, ".remote-agents"))
			write(t, filepath.Join(dir, ".remote-agents", "x"), "x")
		}, protocol.Unsent{}},
		"arquivo mudado": {func(t *testing.T, dir string) { write(t, filepath.Join(dir, "a.txt"), "b\n") }, protocol.Unsent{Files: 1}},
		"arquivo novo":   {func(t *testing.T, dir string) { write(t, filepath.Join(dir, "novo.txt"), "b\n") }, protocol.Unsent{Files: 1}},
		"commit local":   {commit, protocol.Unsent{Commits: 1}},
		"commit em outra branch": {func(t *testing.T, dir string) {
			gitIn(t, dir, "checkout", "-q", "-b", "x")
			commit(t, dir)
			gitIn(t, dir, "checkout", "-q", "main")
		}, protocol.Unsent{Commits: 1}},
		"commit sem branch": {func(t *testing.T, dir string) { gitIn(t, dir, "checkout", "-q", "--detach"); commit(t, dir) }, protocol.Unsent{Commits: 1}},
		"guardado no stash": {func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "a.txt"), "b\n")
			gitIn(t, dir, "stash", "-q")
		}, protocol.Unsent{Stashes: 1}},
		"em outra árvore": {func(t *testing.T, dir string) {
			tree := filepath.Join(filepath.Dir(dir), "arvore")
			gitIn(t, dir, "worktree", "add", "-q", "--detach", tree)
			commit(t, tree)
			write(t, filepath.Join(tree, "novo.txt"), "b\n")
		}, protocol.Unsent{Commits: 1, Files: 1}},
		"árvore apagada": {func(t *testing.T, dir string) {
			tree := filepath.Join(filepath.Dir(dir), "arvore")
			gitIn(t, dir, "worktree", "add", "-q", "-b", "y", tree)
			if err := os.RemoveAll(tree); err != nil {
				t.Fatal(err)
			}
		}, protocol.Unsent{}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := cloned(t)
			c.change(t, dir)
			if got := (Workspace{Dir: dir}).Unsent(context.Background()); got == nil || *got != c.want {
				t.Fatalf("%+v, esperado %+v", got, c.want)
			}
		})
	}
}

// O submódulo tem branches, stash e commits dele, que o repositório de fora não vê.
func TestSubmoduloTambemContaComoTrabalho(t *testing.T) {
	root := t.TempDir()
	sub, up, bare := filepath.Join(root, "sub"), filepath.Join(root, "up"), filepath.Join(root, "up.git")
	for _, repo := range []string{sub, up} {
		gitIn(t, root, "init", "-q", "-b", "main", repo)
		write(t, filepath.Join(repo, "a.txt"), "a\n")
		gitIn(t, repo, "add", ".")
		gitIn(t, repo, "commit", "-q", "-m", "início")
	}
	gitIn(t, up, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "lib")
	gitIn(t, up, "commit", "-q", "-m", "lib")
	gitIn(t, root, "clone", "-q", "--bare", up, bare)
	commit := func(lib string) {
		gitIn(t, lib, "checkout", "-q", "-b", "x")
		write(t, filepath.Join(lib, "a.txt"), "b\n")
		gitIn(t, lib, "commit", "-q", "-am", "só aqui")
	}
	for name, c := range map[string]struct {
		change func(dir, lib string)
		want   protocol.Unsent
	}{
		"limpo": {func(_, _ string) {}, protocol.Unsent{}},
		"branch local": {func(_, lib string) {
			commit(lib)
			gitIn(t, lib, "checkout", "-q", "--detach", "origin/main")
		}, protocol.Unsent{Commits: 1}},
		"ponteiro enviado, commit não": {func(dir, lib string) {
			commit(lib)
			gitIn(t, dir, "commit", "-q", "-am", "atualiza lib")
			gitIn(t, dir, "push", "-q", "origin", "main")
		}, protocol.Unsent{Commits: 1}},
		"arquivo mudado": {func(_, lib string) { write(t, filepath.Join(lib, "a.txt"), "b\n") }, protocol.Unsent{Files: 1}},
		"stash": {func(_, lib string) {
			write(t, filepath.Join(lib, "a.txt"), "b\n")
			gitIn(t, lib, "stash", "-q")
		}, protocol.Unsent{Stashes: 1}},
	} {
		dir := filepath.Join(t.TempDir(), "work")
		gitIn(t, root, "-c", "protocol.file.allow=always", "clone", "-q", "--recurse-submodules", bare, dir)
		c.change(dir, filepath.Join(dir, "lib"))
		if got := (Workspace{Dir: dir}).Unsent(context.Background()); got == nil || *got != c.want {
			t.Errorf("%s: %+v, esperado %+v", name, got, c.want)
		}
		gitIn(t, bare, "update-ref", "refs/heads/main", head(t, up))
	}
	dir := filepath.Join(t.TempDir(), "quebrado")
	gitIn(t, root, "-c", "protocol.file.allow=always", "clone", "-q", "--recurse-submodules", bare, dir)
	write(t, filepath.Join(dir, "lib", ".git"), "gitdir: /nao/existe")
	if got := (Workspace{Dir: dir}).Unsent(context.Background()); got != nil {
		t.Errorf("submódulo que o git não lê: %+v", got)
	}
}

// head é o commit atual do repositório.
func head(t *testing.T, repo string) string {
	t.Helper()
	return revision(t, repo, "HEAD")
}

// revision é o commit de ref.
func revision(t *testing.T, repo, ref string) string {
	t.Helper()
	out, err := Workspace{Dir: repo}.git(context.Background(), "rev-parse", ref)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func TestOutrosClonesDoWorkspace(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	for _, name := range []string{"api", "grupo/site"} { // sem repositório na raiz
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(cloned(t), dir); err != nil {
			t.Fatal(err)
		}
	}
	if got := (Workspace{Dir: root}).Unsent(ctx); got == nil || *got != (protocol.Unsent{}) {
		t.Fatalf("todos limpos: %+v", got)
	}
	site := filepath.Join(root, "grupo", "site")
	write(t, filepath.Join(site, "a.txt"), "b\n")
	gitIn(t, site, "commit", "-q", "-am", "muda")
	write(t, filepath.Join(root, "grupo", "notas.md"), "x")
	if got := (Workspace{Dir: root}).Unsent(ctx); got == nil || *got != (protocol.Unsent{Commits: 1, Files: 1}) {
		t.Fatalf("um com commit e um arquivo solto: %+v", got)
	}

	// Dentro de outro repositório, mesmo ignorado por ele.
	dir := cloned(t)
	write(t, filepath.Join(dir, ".git", "info", "exclude"), "ferramentas/\n")
	if err := os.Mkdir(filepath.Join(dir, "ferramentas"), 0o755); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(dir, "ferramentas", "cli")
	if err := os.Rename(cloned(t), inner); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(inner, "a.txt"), "b\n")
	if got := (Workspace{Dir: dir}).Unsent(ctx); got == nil || *got != (protocol.Unsent{Files: 1}) {
		t.Fatalf("clone ignorado: %+v", got)
	}

	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if got := (Workspace{Dir: dir}).Unsent(stopped); got != nil {
		t.Fatalf("sem tempo de conferir: %+v", got)
	}
	many := t.TempDir()
	for i := range maxRepos + 1 {
		if err := os.MkdirAll(filepath.Join(many, strconv.Itoa(i), ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := (Workspace{Dir: many}).Unsent(ctx); got != nil {
		t.Fatalf("repositórios demais: %+v", got)
	}
}

func TestNaoEnviadoSemRepositorio(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if got := (Workspace{Dir: dir}).Unsent(ctx); got == nil || *got != (protocol.Unsent{}) {
		t.Errorf("vazio: %+v", got)
	}
	write(t, filepath.Join(dir, "notas.md"), "x")
	if got := (Workspace{Dir: dir}).Unsent(ctx); got == nil || got.Files != 1 {
		t.Errorf("arquivos soltos: %+v", got)
	}
	write(t, filepath.Join(dir, ".git"), "gitdir: /nao/existe")
	if got := (Workspace{Dir: dir}).Unsent(ctx); got != nil {
		t.Errorf("repositório que o git não lê: %+v", got)
	}
	if got := (Workspace{Dir: filepath.Join(dir, "nada")}).Unsent(ctx); got != nil {
		t.Errorf("pasta que não existe: %+v", got)
	}
	fresh := t.TempDir()
	gitIn(t, fresh, "init", "-q")
	if got := (Workspace{Dir: fresh}).Unsent(ctx); got == nil || *got != (protocol.Unsent{}) {
		t.Errorf("sem commits: %+v", got)
	}
}

func TestRespostaDoWorkspaceTrazONaoEnviado(t *testing.T) {
	dir, _ := agentRepo(t)
	raw, err := Workspace{Dir: dir}.Answer(context.Background(), "")
	var c Changes
	if err == nil {
		err = json.Unmarshal(raw, &c)
	}
	if err != nil || c.Unsent == nil || c.Unsent.Commits != 1 || c.Unsent.Files == 0 {
		t.Fatalf("%+v %v", c.Unsent, err)
	}
}

// Unsent olha qualquer branch do servidor: uma nova e sem commits próprios dá zero,
// e mesmo assim não há o que clonar.
func TestBranchQueOServidorTem(t *testing.T) {
	main := func(t *testing.T, dir string) string { return revision(t, dir, "origin/main") }
	for name, c := range map[string]struct {
		change func(t *testing.T, dir string)
		want   func(t *testing.T, dir string) string
	}{
		"a do clone":                 {func(*testing.T, string) {}, main},
		"nova, sem commits próprios": {func(t *testing.T, dir string) { gitIn(t, dir, "checkout", "-q", "-b", "nova") }, nil},
		"enviada sem -u": {func(t *testing.T, dir string) {
			bare := filepath.Join(t.TempDir(), "b.git")
			gitIn(t, dir, "init", "-q", "--bare", bare)
			gitIn(t, dir, "remote", "set-url", "origin", bare)
			gitIn(t, dir, "checkout", "-q", "-b", "nova")
			write(t, filepath.Join(dir, "b.txt"), "b\n")
			gitIn(t, dir, "add", ".")
			gitIn(t, dir, "commit", "-q", "-m", "b")
			gitIn(t, dir, "push", "-q", "origin", "nova")
		}, head},
		"commit que não foi": {func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, "a.txt"), "b\n")
			gitIn(t, dir, "commit", "-q", "-am", "muda")
		}, main},
		"HEAD solto":     {func(t *testing.T, dir string) { gitIn(t, dir, "checkout", "-q", "--detach") }, nil},
		"sem o servidor": {func(t *testing.T, dir string) { gitIn(t, dir, "remote", "remove", "origin") }, nil},
		"tag com o mesmo nome": {func(t *testing.T, dir string) {
			gitIn(t, dir, "checkout", "-q", "-b", "v1")
			gitIn(t, dir, "tag", "origin/v1")
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			dir := cloned(t)
			c.change(t, dir)
			want := ""
			if c.want != nil {
				want = c.want(t, dir)
			}
			got, err := Workspace{Dir: dir}.Summary(context.Background())
			if err != nil || got.Sent == nil || *got.Sent != want {
				t.Errorf("Sent = %v, esperado %q (%v)", got.Sent, want, err)
			}
		})
	}
	got, err := Workspace{Dir: t.TempDir()}.Summary(context.Background())
	if err != nil || got.Repo || got.Sent != nil {
		t.Errorf("sem repositório: %+v %v", got, err)
	}
}

// O endereço diz de quem é o branch enviado, e nunca leva a credencial.
func TestEnderecoDoOrigin(t *testing.T) {
	const want = "https://git.example.com/acme/Loja"
	for name, c := range map[string]struct {
		url, push, want string
	}{
		"simples":            {"https://git.example.com/acme/Loja", "", want},
		"com .git e barra":   {"https://git.example.com/acme/Loja.git/", "", want},
		"maiúsculas no host": {"https://Git.Example.com/acme/Loja", "", want},
		"com credencial":     {"https://ana:senha-secreta@git.example.com/acme/Loja.git?token=senha-secreta#senha-secreta", "", want},
		"SSH":                {"ssh://git@git.example.com/acme/Loja.git", "", "ssh://git.example.com/acme/Loja"},
		"SSH curto":          {"git@git.example.com:acme/Loja.git", "", "ssh://git.example.com/acme/Loja"},
		"envia ao mesmo":     {want, want + ".git", want},
		"envia a outro":      {want, "https://git.example.com/ana/Loja", ""},
		"pasta":              {"/tmp/loja", "", ""},
		"não é um endereço":  {"https://ana:senha-secreta@git.example.com:porta/loja", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := cloned(t)
			gitIn(t, dir, "remote", "set-url", "origin", c.url)
			if c.push != "" {
				gitIn(t, dir, "remote", "set-url", "--push", "origin", c.push)
			}
			got, err := Workspace{Dir: dir}.Summary(context.Background())
			if err != nil || got.Origin != c.want {
				t.Errorf("Origin = %q, esperado %q (%v)", got.Origin, c.want, err)
			}
			if raw, _ := json.Marshal(got); strings.Contains(string(raw), "senha-secreta") {
				t.Errorf("a credencial saiu: %s", raw)
			}
		})
	}
	dir := cloned(t)
	gitIn(t, dir, "remote", "remove", "origin")
	if got, err := (Workspace{Dir: dir}).Summary(context.Background()); err != nil || got.Origin != "" {
		t.Errorf("sem origin: %q %v", got.Origin, err)
	}
}

// Os lugares em que o git não mostra a mudança sozinho. Em cada um, o trabalho é
// contado, ou a resposta é que não dá para saber; nunca que tudo foi enviado.
func TestTrabalhoQueOGitEsconde(t *testing.T) {
	const sub = `cd ..; git init -q -b main s; (cd s; echo a>a; git add .; git commit -qm a)
git init -q -b main u; (cd u; echo a>a; git add .; git commit -qm a; git submodule add -q ../s lib; git commit -qm lib)
rm -rf work; git clone -q "$PWD/u" work; cd work; `
	const wt = `echo '/wt*' >> .git/info/exclude; git worktree add -q -b y wt; `
	for name, c := range map[string]struct {
		script string
		want   *protocol.Unsent // nil: não se sabe
	}{
		"limpo":                           {`true`, &protocol.Unsent{}},
		"outra árvore na mesma pasta":     {wt + `echo x > wt/n`, &protocol.Unsent{Files: 1}},
		"árvore movida com mv":            {wt + `mv wt wt2; echo x > wt2/n`, &protocol.Unsent{Files: 1}},
		"árvore copiada":                  {wt + `cp -R wt wt2; echo x > wt2/n`, &protocol.Unsent{Files: 1}},
		"commit solto na árvore movida":   {wt + `mv wt wt2; cd wt2; git checkout -q --detach; echo b > a.txt; git commit -qam b`, &protocol.Unsent{Commits: 1}},
		"submódulo não iniciado, vazio":   {sub + `true`, &protocol.Unsent{}},
		"arquivo sem iniciar o módulo":    {sub + `echo x > lib/n`, nil},
		"módulo sem o .git":               {sub + `git submodule update -q --init; rm lib/.git; echo x > lib/a`, nil},
		"commit em módulo com deinit":     {sub + `git submodule update -q --init; cd lib; git checkout -q -b z; echo b>a; git commit -qam b; cd ..; git submodule deinit -q -f lib`, &protocol.Unsent{Commits: 1}},
		"stash em módulo com deinit":      {sub + `git submodule update -q --init; cd lib; echo b>a; git stash -q; echo c>a; git stash -q; cd ..; git submodule deinit -q -f lib`, &protocol.Unsent{Stashes: 2}},
		"módulo enviado, com deinit":      {sub + `git submodule update -q --init; git submodule deinit -q -f lib`, &protocol.Unsent{}},
		"módulo ignorado na configuração": {sub + `git submodule update -q --init; git config submodule.lib.ignore all; echo x>lib/a`, &protocol.Unsent{Files: 1}},
		"repositório sem árvore":          {`echo '/b' >> .git/info/exclude; git init -q --bare b`, nil},
		"skip-worktree":                   {`git update-index --skip-worktree a.txt; echo x > a.txt`, nil},
		"skip-worktree sem o arquivo":     {`git update-index --skip-worktree a.txt; rm a.txt`, &protocol.Unsent{}},
		"assume-unchanged":                {`git update-index --assume-unchanged a.txt; echo x > a.txt`, nil},
		"rebase parado com autostash":     {`echo x > a.txt; GIT_SEQUENCE_EDITOR='printf "break\n" >' git rebase -q -i --autostash HEAD`, nil},
		"rebase parado em outra árvore":   {wt + `cd wt; echo x > a.txt; GIT_SEQUENCE_EDITOR='printf "break\n" >' git rebase -q -i --autostash HEAD`, nil},
		"rebase parado em árvore movida":  {wt + `cd wt; echo x > a.txt; GIT_SEQUENCE_EDITOR='printf "break\n" >' git rebase -q -i --autostash HEAD; cd ..; mv wt wt2`, nil},
		"merge parado com autostash":      {`git checkout -q -b m; git commit -q --allow-empty -m m; git update-ref refs/remotes/origin/m m; git checkout -q -; echo x > a.txt; git merge -q --no-ff --no-commit --autostash m`, nil},
		"cherry-pick parado sem mudança":  {`c=$(git commit-tree -p HEAD -m v HEAD^{tree}); d=$(git commit-tree -p $c -m w HEAD^{tree}); git cherry-pick $c $d || true; test -z "$(git status --porcelain)"`, nil},
		"bisect parado, tudo enviado":     {`git bisect start -q; git bisect bad`, &protocol.Unsent{}},
		"link em ciclo":                   {`ln -s . ciclo; git add ciclo`, &protocol.Unsent{Files: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := cloned(t)
			cmd := exec.Command("bash", "-ec", c.script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Ana", "GIT_AUTHOR_EMAIL=ana@example.com", "GIT_COMMITTER_NAME=Ana", "GIT_COMMITTER_EMAIL=ana@example.com",
				"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=protocol.file.allow", "GIT_CONFIG_VALUE_0=always")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			got := (Workspace{Dir: dir}).Unsent(context.Background())
			if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
				t.Errorf("%+v, esperado %+v", got, c.want)
			}
		})
	}
}
