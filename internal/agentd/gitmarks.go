package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"remote-agents/internal/protocol"
)

const (
	// GitCommandName é o nome com que o agentd, chamado no lugar do git, sabe que
	// deve pôr a marca do agente nos commits (ver RunGit).
	GitCommandName = "git"
	// GitBinEnv é a pasta desse git. O shell de login refaz o PATH, e a imagem a
	// devolve ao começo dele (/etc/profile.d).
	GitBinEnv = "AGENTD_GIT_BIN"
	// GitMarksEnv é a pasta com as linhas de cada sessão.
	GitMarksEnv = "AGENTD_GIT_MARKS"
	// GitTrailersEnv são as linhas, em JSON, das sessões que o próprio agentd abre
	// antes de a plataforma abrir a primeira.
	GitTrailersEnv = "AGENTD_GIT_TRAILERS"
)

// GitMarks guarda as linhas que identificam o agente nos commits de cada
// sessão. Quem as escreve é o control plane, ao abrir a sessão. É informação,
// não prova: o agente roda com o mesmo usuário e consegue mudá-las.
type GitMarks struct {
	// Bin recebe o git das sessões, refeito a cada início.
	Bin string
	// Dir fica num volume: a sessão que volta depois de suspender segue marcada.
	Dir string
	Log *slog.Logger
}

// trailersKey leva, no contexto de Create, as linhas da sessão que vai abrir: o
// nome dela pode ser escolhido só lá dentro.
type trailersKey struct{}

// WithTrailers diz como marcar os commits da sessão que se vai criar com ctx.
func WithTrailers(ctx context.Context, trailers []string) context.Context {
	return context.WithValue(ctx, trailersKey{}, trailers)
}

// Install põe em Bin o git das sessões, que é o próprio agentd (self).
func (g GitMarks) Install(self string) error {
	if err := errors.Join(os.MkdirAll(g.Bin, 0o700), os.MkdirAll(g.Dir, 0o700)); err != nil {
		return fmt.Errorf("preparando o git das sessões: %w", err)
	}
	link := filepath.Join(g.Bin, GitCommandName)
	if err := os.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("trocando o git das sessões: %w", err)
	}
	return os.Symlink(self, link)
}

// Prepare deixa a marca pronta antes de a sessão abrir e devolve as variáveis
// dela. Uma falha não impede a sessão: vale a origem da sandbox. Quem põe Bin no
// PATH é withGitBin.
func (g GitMarks) Prepare(ctx context.Context, session string) []string {
	// Sem as linhas, é o agentd reabrindo uma sessão: vale o que está guardado.
	if trailers, ok := ctx.Value(trailersKey{}).([]string); ok {
		if err := g.Set(session, trailers); err != nil {
			g.Log.Warn("os commits da sessão sairão com a marca da origem da sandbox", "sessao", session, "erro", err)
		}
	}
	return []string{GitBinEnv + "=" + g.Bin, GitMarksEnv + "=" + g.Dir}
}

// withGitBin põe o git das sessões no começo do PATH da linha. O tmux ignora um
// PATH passado com -e: numa sessão nova, vale o de quem o chamou.
func withGitBin(line string) string { return `PATH="$` + GitBinEnv + `:$PATH"; ` + line }

// originMark guarda a marca da primeira sessão que a plataforma abriu na sandbox:
// a da tarefa ou a da pessoa. Não é um nome válido de sessão.
const originMark = ".origem"

// Set guarda as linhas da sessão; nenhuma deixa os commits dela sem marca. Se
// falhar, a de uma sessão anterior com o mesmo nome já não vale.
func (g GitMarks) Set(session string, trailers []string) error {
	if trailers == nil {
		trailers = []string{}
	}
	data, err := json.Marshal(trailers)
	if err != nil {
		return err
	}
	if err := os.Remove(markFile(g.Dir, session)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Stat(markFile(g.Dir, originMark)); errors.Is(err, os.ErrNotExist) {
		if err := writeMark(markFile(g.Dir, originMark), data); err != nil {
			return err
		}
	}
	return writeMark(markFile(g.Dir, session), data)
}

// driversMark guarda os nomes de quem conduziu a sandbox sem ser o dono. Vale para todas
// as sessões, porque quem conduz uma alcança as outras. Não é um nome válido de sessão.
const driversMark = ".conduzida"

// maxDrivers é quantos nomes cabem num commit, com as outras linhas.
const maxDrivers = 2

// AddDriver põe a pessoa nos commits que a sandbox fizer daqui em diante. Não se desfaz:
// o agente segue fazendo o que ela pediu.
func (g GitMarks) AddDriver(name string) {
	path := markFile(g.Dir, driversMark)
	names := readDrivers(g.Dir)
	if name == "" || slices.Contains(names, name) {
		return
	}
	data, err := json.Marshal(append(names, name))
	if err == nil {
		err = writeMark(path, data)
	}
	if err != nil {
		g.Log.Warn("os commits não vão dizer quem conduziu a sessão", "erro", err)
	}
}

func readDrivers(dir string) []string {
	var names []string
	if data, err := os.ReadFile(markFile(dir, driversMark)); err != nil || json.Unmarshal(data, &names) != nil {
		return nil
	}
	return names
}

// withDrivers acrescenta quem conduziu às linhas de uma sessão marcada. Com mais gente
// do que cabe, ficam os primeiros e a conta do resto.
func withDrivers(trailers, names []string) []string {
	if len(trailers) == 0 {
		return trailers
	}
	for i, name := range names {
		if i == maxDrivers-1 && len(names) > maxDrivers {
			name = fmt.Sprintf("mais %d pessoas", len(names)-i)
		}
		if i < maxDrivers && len(trailers) < protocol.MaxTrailers {
			trailers = append(trailers, protocol.DrivenBy(name))
		}
	}
	return trailers
}

func writeMark(path string, data []byte) error {
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func markFile(dir, session string) string { return filepath.Join(dir, session+".json") }

// sessionTrailers são as linhas da sessão de quem chama o git; nenhuma fora de
// uma sessão ou se o arquivo não presta: a falta da marca não impede o commit.
func sessionTrailers(getenv func(string) string) []string {
	session, dir := getenv(protocol.SessionEnv), getenv(GitMarksEnv)
	if dir == "" || !protocol.ValidID(session) {
		return nil
	}
	data, err := os.ReadFile(markFile(dir, session))
	if errors.Is(err, os.ErrNotExist) {
		data, err = os.ReadFile(markFile(dir, originMark))
	}
	if errors.Is(err, os.ErrNotExist) {
		data, err = []byte(getenv(GitTrailersEnv)), nil
	}
	var trailers []string
	if err != nil || json.Unmarshal(data, &trailers) != nil || !protocol.ValidTrailers(trailers) {
		return nil
	}
	if trailers = withDrivers(trailers, readDrivers(dir)); !protocol.ValidTrailers(trailers) {
		return nil
	}
	return trailers
}
