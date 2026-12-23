package agentd

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// SavedUpdate leva ao código de agora o workspace salvo num blueprint, que depois do
// teste é salvo de novo no lugar do anterior. Por isso, nada que ele tenha a mais é
// descartado: o que não dá para manter encerra a atualização com o motivo.
type SavedUpdate struct {
	// Done diz que o workspace ficou no commit do remoto.
	Done bool
	// Note conta o que mudou e o que ficou.
	Note string
}

// maxKeptShown limita os arquivos mantidos que a nota cita.
const maxKeptShown = 20

// updateSaved troca o workspace para a ponta do branch. Arquivos novos, ignorados e
// mudanças não commitadas ficam, a não ser que o remoto tenha mudado os mesmos
// arquivos. Um commit que nunca foi enviado sairia do código: também impede.
func (b Bootstrap) updateSaved(ctx context.Context) error {
	origin, err := b.Git(ctx, b.Workdir, nil, "config", "--get", "remote.origin.url")
	if err != nil || repoName(origin) != repoName(b.RepoURL) {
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
	if _, err := b.Git(ctx, b.Workdir, nil, "checkout", "--no-overwrite-ignore", "-B", branch, "origin/"+branch); err != nil {
		return fmt.Errorf("o código novo de %s não coube sobre o que o workspace salvo tem a mais; nada foi juntado nem descartado: %w", branch, err)
	}
	kept, err := b.Git(ctx, b.Workdir, nil, "status", "--porcelain")
	if err != nil {
		return err
	}
	b.Saved.Done, b.Saved.Note = true, savedNote(was, branch, kept)
	return nil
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

func savedNote(was, branch, kept string) string {
	var note strings.Builder
	if was != branch {
		fmt.Fprintf(&note, "O workspace salvo estava em %s e passou para %s.\n", was, branch)
	}
	if kept != "" {
		files := strings.Split(kept, "\n")
		fmt.Fprintf(&note, "Arquivos do workspace salvo que não estão no git, mantidos: %d.\n", len(files))
		for _, f := range files[:min(len(files), maxKeptShown)] {
			note.WriteString(f + "\n")
		}
		if more := len(files) - maxKeptShown; more > 0 {
			fmt.Fprintf(&note, "… e mais %d.\n", more)
		}
	}
	return note.String()
}
