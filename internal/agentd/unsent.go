package agentd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"remote-agents/internal/protocol"
)

// platformDir é a pasta das ferramentas da plataforma, que não é trabalho do
// agente.
const platformDir = ".remote-agents"

// maxRepos é quantos repositórios de um workspace se conferem. Além disso, não dá
// para saber.
const maxRepos = 100

// Unsent conta o que só existe neste workspace: nos repositórios dele, inclusive
// submódulos e outros clones em qualquer pasta, e fora deles. Compara com o que
// cada um já sabia do servidor, sem falar com ele: com o servidor fora do ar, a
// resposta é a mesma. nil quer dizer que não dá para saber.
func (w Workspace) Unsent(ctx context.Context) *protocol.Unsent {
	var u protocol.Unsent
	repos, err := findRepos(ctx, w.Dir, &u.Files)
	if err != nil {
		return nil
	}
	stores := map[string][]worktree{} // as árvores de um repositório dividem as branches
	seen := map[string]bool{}
	for _, dir := range repos {
		if err := (Workspace{Dir: dir}).addTrees(ctx, stores, seen, &u); err != nil {
			return nil
		}
	}
	for store, trees := range stores {
		revs := []string{}
		for _, tree := range trees {
			revs = append(revs, tree.head)
		}
		if err := (Workspace{Dir: trees[0].dir}).addCommits(ctx, revs, &u); err != nil {
			return nil
		}
		if err := checkPaused(store); err != nil {
			return nil
		}
		if err := addModules(ctx, store, stores, &u); err != nil {
			return nil
		}
	}
	return &u
}

// findRepos acha os repositórios do workspace e soma em loose os arquivos que não
// estão em nenhum. Uma pasta que não se consegue ler pode esconder trabalho.
func findRepos(ctx context.Context, root string, loose *int) ([]string, error) {
	var repos []string
	var walk func(dir string, inside bool) error
	walk = func(dir string, inside bool) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == ".git" }) {
			if len(repos) == maxRepos {
				return fmt.Errorf("mais de %d repositórios", maxRepos)
			}
			repos, inside = append(repos, dir), true
		}
		if isGitDir(dir) {
			return fmt.Errorf("%s: um repositório sem árvore não diz o que já foi enviado", dir)
		}
		for _, e := range entries {
			if e.Name() == ".git" || dir == root && (e.Name() == platformDir || e.Name() == "lost+found") {
				continue
			}
			if e.IsDir() {
				if err := walk(filepath.Join(dir, e.Name()), inside); err != nil {
					return err
				}
			} else if !inside {
				*loose++
			}
		}
		return nil
	}
	return repos, walk(root, false)
}

// store é a pasta dos commits do repositório. Um .git que o git não lê é um erro:
// ele responderia pelo repositório de fora.
func (w Workspace) store(ctx context.Context) (string, error) {
	out, err := w.git(ctx, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir")
	if err != nil {
		return "", err
	}
	top, store, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	dir, err := filepath.EvalSymlinks(w.Dir)
	if err != nil {
		return "", err
	}
	if top != dir {
		return "", fmt.Errorf("%s: o git não lê o repositório", w.Dir)
	}
	return store, nil
}

// addTrees soma os arquivos da árvore e os das outras do mesmo repositório, que
// podem estar em qualquer pasta. A que foi movida ou copiada sem o git saber só
// aparece na varredura, e por isso cada uma se confere.
func (w Workspace) addTrees(ctx context.Context, stores map[string][]worktree, seen map[string]bool, u *protocol.Unsent) error {
	store, err := w.store(ctx)
	if err != nil {
		return err
	}
	listed, err := w.worktrees(ctx)
	if err != nil {
		return err
	}
	for _, dir := range append([]string{w.Dir}, listed...) {
		tree := Workspace{Dir: dir}
		top, err := tree.git(ctx, "rev-parse", "--show-toplevel")
		if err != nil {
			return err
		}
		tree.Dir = strings.TrimSpace(string(top))
		if seen[tree.Dir] {
			continue
		}
		seen[tree.Dir] = true
		if err := tree.addFiles(ctx, u); err != nil {
			return err
		}
		stores[store] = append(stores[store], worktree{tree.Dir, tree.head(ctx)})
	}
	return nil
}

// addFiles soma os arquivos mudados ou novos de uma árvore.
func (w Workspace) addFiles(ctx context.Context, u *protocol.Unsent) error {
	index, err := w.git(ctx, "ls-files", "-s", "-v", "-z")
	if err != nil {
		return err
	}
	for _, entry := range strings.Split(string(index), "\x00") {
		meta, name, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		path := filepath.Join(w.Dir, name)
		if strings.HasPrefix(meta[1:], " 160000 ") {
			// Sem repositório, o que há na pasta de um submódulo não aparece no status.
			if left, err := os.ReadDir(path); err == nil && len(left) > 0 && !isRepo(path) {
				return fmt.Errorf("%s: submódulo sem repositório", path)
			}
			continue
		}
		if meta[0] != 'H' { // skip-worktree e assume-unchanged escondem as mudanças
			if _, err := os.Lstat(path); err == nil {
				return fmt.Errorf("%s: o git não olha o arquivo", path)
			}
		}
	}
	// O conteúdo dos submódulos é contado neles; aqui, só o commit apontado.
	out, err := w.git(ctx, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=dirty", "--", ".", ":(exclude)"+platformDir)
	if err != nil {
		return err
	}
	u.Files += countLines(out)
	return nil
}

// head é o commit atual, que pode não estar em nenhuma branch; vazio, ainda não
// há commits.
func (w Workspace) head(ctx context.Context) string {
	out, err := w.git(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// addCommits soma os commits, de qualquer branch ou de heads, e os stashes que só
// existem no repositório.
func (w Workspace) addCommits(ctx context.Context, heads []string, u *protocol.Unsent) error {
	args := []string{"rev-list", "--count", "--branches"}
	for _, head := range heads {
		if head != "" {
			args = append(args, head)
		}
	}
	out, err := w.git(ctx, append(args, "--not", "--remotes")...)
	if err != nil {
		return err
	}
	commits, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return err
	}
	u.Commits += commits
	// Sem o "git stash list", que exige uma árvore de arquivos.
	if out, err = w.git(ctx, "for-each-ref", "refs/stash"); err != nil || len(out) == 0 {
		return err
	}
	if out, err = w.git(ctx, "rev-list", "--walk-reflogs", "refs/stash", "--"); err != nil {
		return err
	}
	u.Stashes += countLines(out)
	return nil
}

// checkPaused recusa o repositório com uma operação parada no meio, em qualquer
// árvore: o que ela guardou (autostash) ou ainda vai aplicar não está em nenhuma
// branch nem no status. O bisect não guarda nada.
func checkPaused(store string) error {
	trees, err := filepath.Glob(filepath.Join(store, "worktrees", "*"))
	if err != nil {
		return err
	}
	for _, dir := range append(trees, store) {
		for _, name := range []string{"rebase-merge", "rebase-apply", "sequencer", "MERGE_AUTOSTASH"} {
			if _, err := os.Lstat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("%s: há um %s parado", dir, name)
			}
		}
	}
	return nil
}

// addModules soma os commits dos submódulos que não têm mais pasta no workspace:
// o deinit apaga a pasta e guarda o repositório.
func addModules(ctx context.Context, store string, stores map[string][]worktree, u *protocol.Unsent) error {
	return filepath.WalkDir(filepath.Join(store, "modules"), func(path string, e os.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil || !e.IsDir() || !isGitDir(path) {
			return err
		}
		if _, ok := stores[path]; ok {
			return filepath.SkipDir // tem pasta, e os submódulos dele entram com ele
		}
		if err := checkPaused(path); err != nil {
			return err
		}
		repo := Workspace{Dir: path}
		if err := repo.addCommits(ctx, []string{repo.head(ctx)}, u); err != nil {
			return err
		}
		if err := addModules(ctx, path, stores, u); err != nil {
			return err
		}
		return filepath.SkipDir
	})
}

// isGitDir diz se a pasta é o repositório em si, sem árvore de arquivos.
func isGitDir(dir string) bool {
	for _, name := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return false
		}
	}
	return true
}

// worktree é uma árvore de arquivos e o commit em que ela está.
type worktree struct{ dir, head string }

// worktrees são as pastas das árvores que o repositório conhece. As apagadas não
// têm mais arquivos, e as branches delas entram na conta de qualquer jeito.
func (w Workspace) worktrees(ctx context.Context) ([]string, error) {
	out, err := w.git(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	dirs := []string{}
	for _, block := range strings.Split(strings.TrimSpace(string(out)), "\n\n") {
		lines := strings.Split(block, "\n")
		dir := strings.TrimPrefix(lines[0], "worktree ")
		if _, err := os.Stat(dir); err == nil && !slices.Contains(lines, "bare") {
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}

func countLines(out []byte) int {
	text := strings.TrimSpace(string(out))
	if text == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}
