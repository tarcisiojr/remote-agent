package agentd

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// SavedUpdate leva ao código de agora o workspace salvo num blueprint, que depois do
// teste é salvo de novo no lugar do anterior. Por isso, nada que ele tenha a mais é
// descartado: o que não dá para manter encerra a atualização com o motivo.
type SavedUpdate struct {
	// Done diz que o workspace ficou no commit do remoto.
	Done bool
	// Note diz de que branch o workspace saiu, se mudou.
	Note string
}

// maxKeptShown limita os arquivos mantidos que a nota cita.
const maxKeptShown = 20

// updateSaved troca o workspace para a ponta do branch. Arquivos novos, ignorados e
// mudanças não commitadas ficam, a não ser que o remoto tenha mudado os mesmos
// arquivos. Um commit que nunca foi enviado, aqui ou num submódulo, sairia do código:
// também impede.
func (b Bootstrap) updateSaved(ctx context.Context) error {
	origin, err := b.Git(ctx, b.Workdir, nil, "config", "--get", "remote.origin.url")
	if err == nil && hasSecret(origin) { // quem a pôs lá precisa trocá-la: limpar calado a esconderia
		return errors.New("o workspace salvo no blueprint tem uma credencial no endereço da remota do git: troque-a no servidor de código e salve o blueprint de novo sem ela")
	}
	if err != nil || !sameRepo(origin, b.RepoURL) {
		return errors.New("o workspace salvo no blueprint não é deste repositório")
	}
	was, err := b.Git(ctx, b.Workdir, nil, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return errors.New("o workspace salvo no blueprint não tem nenhum commit")
	}
	// Antes de buscar: o branch já apagado ou reescrito no remoto ainda conta como enviado.
	sent, err := b.Git(ctx, b.Workdir, nil, "for-each-ref", "--format=%(objectname)", "refs/remotes")
	if err != nil {
		return err
	}
	if _, err := b.Git(ctx, b.Workdir, nil, "remote", "set-url", "origin", b.RepoURL); err != nil {
		return err
	}
	if _, err := b.Git(ctx, b.Workdir, nil, "fetch", "--prune", "origin"); err != nil {
		return fmt.Errorf("buscando o código novo: %w", err)
	}
	branch, err := b.targetBranch(ctx)
	if err != nil {
		return err
	}
	for ref, name := range map[string]string{"HEAD": was, "refs/heads/" + branch: branch} {
		if commits, err := b.unsent(ctx, ref, strings.Fields(sent)); err != nil {
			return err
		} else if commits != "" {
			return fmt.Errorf("o branch %s do workspace salvo tem commits que nunca foram enviados ao remoto (%s): envie-os ou salve o blueprint de novo sem eles", name, commits)
		}
	}
	if err := unsentModules(ctx, b.Workdir, ""); err != nil {
		return err
	}
	if err := b.switchKeeping(ctx, branch); err != nil {
		return fmt.Errorf("o código novo de %s não coube sobre o que o workspace salvo tem a mais; nada foi juntado nem descartado: %w", branch, err)
	}
	b.Saved.Done = true
	if was != branch {
		b.Saved.Note = fmt.Sprintf("O workspace salvo estava em %s e passou para %s.\n", was, branch)
	}
	return nil
}

// hasSecret diz se o endereço traz uma senha, ou um token no lugar do usuário.
func hasSecret(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return false
	}
	_, password := u.User.Password()
	return password || strings.HasPrefix(u.Scheme, "http") && len(u.User.Username()) >= 20
}

// unsent são os commits de ref que o remoto não tem nem teve, no máximo três; vazio se
// não há, ou se ref não existe.
func (b Bootstrap) unsent(ctx context.Context, ref string, sent []string) (string, error) {
	if _, err := b.Git(ctx, b.Workdir, nil, "rev-parse", "--verify", "--quiet", ref); err != nil {
		return "", nil
	}
	args := append([]string{"log", "--format=%h", "--max-count=3", ref, "--not", "--remotes"}, sent...)
	out, err := b.Git(ctx, b.Workdir, nil, args...)
	if err != nil {
		return "", fmt.Errorf("conferindo os commits do workspace salvo: %w", err)
	}
	return strings.Join(strings.Fields(out), ", "), nil
}

// unsentModules recusa o submódulo iniciado, em qualquer nível, que está num commit nunca
// enviado: a preparação que o atualiza o tiraria do código. prefix é o caminho de dir no
// workspace. A configuração do submódulo pode ser de qualquer um: nada dela roda.
func unsentModules(ctx context.Context, dir, prefix string) error {
	outer := Workspace{Dir: dir, Offline: true}
	index, err := outer.git(ctx, "ls-files", "-s", "-z")
	if err != nil {
		return err
	}
	for _, entry := range strings.Split(string(index), "\x00") {
		meta, name, _ := strings.Cut(entry, "\t")
		path := filepath.Join(dir, name)
		if !strings.HasPrefix(meta, "160000 ") || !isRepo(path) {
			continue
		}
		module, shown := Workspace{Dir: path, Offline: true}, filepath.Join(prefix, name)
		if _, err := module.store(ctx); err != nil {
			return fmt.Errorf("não dá para conferir o submódulo %s do workspace salvo: %w", shown, err)
		}
		if head := module.head(ctx); head != "" {
			args := []string{"rev-list", "--abbrev-commit", "--max-count=3", head, "--not", "--remotes"}
			// O commit que o repositório de fora aponta foi enviado com ele, e pode não estar
			// em nenhum branch que o submódulo conhece.
			if known, err := outer.git(ctx, "rev-parse", "--verify", "--quiet", "HEAD:"+name); err == nil {
				if _, err := module.git(ctx, "cat-file", "-e", strings.TrimSpace(string(known))); err == nil {
					args = append(args, strings.TrimSpace(string(known)))
				}
			}
			commits, err := module.git(ctx, args...)
			if err != nil {
				return fmt.Errorf("não dá para conferir o submódulo %s do workspace salvo: %w", shown, err)
			}
			if len(commits) > 0 {
				return fmt.Errorf("o submódulo %s do workspace salvo tem commits que nunca foram enviados ao remoto (%s): envie-os ou salve o blueprint de novo sem eles", shown, strings.Join(strings.Fields(string(commits)), ", "))
			}
		}
		if err := unsentModules(ctx, path, shown); err != nil {
			return err
		}
	}
	return nil
}

// kept lista o que o workspace leva a mais que o git, depois da preparação e dos comandos:
// é o que será salvo.
func (w Workspace) kept(ctx context.Context) string {
	out, err := w.git(ctx, "status", "--porcelain", "--untracked-files=normal", "--", ".", ":(exclude)"+platformDir)
	if err != nil {
		return "Não foi possível listar o que o workspace tem além do git.\n"
	}
	if len(out) == 0 {
		return ""
	}
	files := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	var note strings.Builder
	fmt.Fprintf(&note, "Arquivos novos ou mudados que não estão no git, e ficam: %d.\n", len(files))
	for _, f := range files[:min(len(files), maxKeptShown)] {
		note.WriteString(f + "\n")
	}
	if more := len(files) - maxKeptShown; more > 0 {
		fmt.Fprintf(&note, "… e mais %d.\n", more)
	}
	return note.String()
}
