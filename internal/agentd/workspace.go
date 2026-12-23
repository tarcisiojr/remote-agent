package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"remote-agents/internal/protocol"
)

// Limites da resposta de workspace, que cabe num frame do canal de controle.
const (
	maxChangedFiles = 300
	maxCommits      = 50
	maxPatch        = 512 << 10
	maxCountedFile  = 512 << 10
	gitTimeout      = 15 * time.Second
)

// Estados de um arquivo mudado.
const (
	FileAdded     = "added"
	FileModified  = "modified"
	FileDeleted   = "deleted"
	FileRenamed   = "renamed"
	FileUntracked = "untracked"
)

// O que o agentd responde sobre o workspace.
type (
	Changes    = protocol.Changes
	Commit     = protocol.Commit
	FileChange = protocol.FileChange
	FileDiff   = protocol.FileDiff
)

// Workspace responde o que mudou no repositório da sandbox.
//
// O repositório é do agente: a configuração dele pode pedir programas para
// comparar arquivos. O git roda sem o diff externo, o textconv, o fsmonitor e os
// hooks. Os filtros (filter.*.clean) ainda rodam no status: são programas do
// agente, com as permissões que ele já tem na sandbox.
type Workspace struct {
	Dir string
	// Activity dá o diário dos agentes; nil, só o git.
	Activity func() []Activity
	// Offline impede o git de falar com qualquer servidor: a configuração do repositório
	// pode ser de qualquer um.
	Offline bool
}

// Answer responde ao pedido: o resumo (path vazio) ou o diff do arquivo.
func (w Workspace) Answer(ctx context.Context, path string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	if path == "" {
		summary, err := w.Summary(ctx)
		if err != nil {
			return nil, err
		}
		summary.Unsent = w.Unsent(ctx)
		return json.Marshal(summary)
	}
	d, err := w.Diff(ctx, path)
	if err != nil {
		return nil, err
	}
	// O JSON escapa o texto e pode crescer: corta até caber no canal.
	for {
		data, err := json.Marshal(d)
		if err != nil || len(data) <= protocol.MaxWorkspaceData {
			return data, err
		}
		d.Patch, d.Truncated = strings.ToValidUTF8(d.Patch[:len(d.Patch)/2], ""), true
	}
}

// git roda o git no workspace sem nada que o repositório possa executar.
func (w Workspace) git(ctx context.Context, args ...string) ([]byte, error) {
	safe := []string{
		"-C", w.Dir, "-c", "core.quotepath=off", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null",
		"-c", "diff.external=", "-c", "log.showSignature=false", "--no-pager",
	}
	cmd := exec.CommandContext(ctx, "git", append(safe, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	if w.Offline {
		cmd.Env = append(cmd.Env, "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// Summary lista os commits e os arquivos mudados desde a base.
func (w Workspace) Summary(ctx context.Context) (Changes, error) {
	c := Changes{Commits: []Commit{}, Files: []FileChange{}, Activity: []Activity{}}
	if w.Activity != nil {
		c.Activity = w.Activity()
	}
	if _, err := w.git(ctx, "rev-parse", "--is-inside-work-tree"); err != nil {
		return c, nil // sem repositório, só o diário
	}
	c.Repo = true
	branch, _ := w.git(ctx, "rev-parse", "--abbrev-ref", "HEAD")
	c.Branch = strings.TrimSpace(string(branch))
	c.Sent, c.Origin = new(w.sent(ctx, c.Branch)), w.origin(ctx)
	base, mergeBase := w.base(ctx)
	c.Base = base
	var err error
	if c.Commits, err = w.commits(ctx, mergeBase); err != nil {
		return c, err
	}
	if c.Files, err = w.files(ctx, mergeBase); err != nil {
		return c, err
	}
	untracked, err := w.untracked(ctx)
	if err != nil {
		return c, err
	}
	c.Files = append(c.Files, untracked...)
	if len(c.Files) > maxChangedFiles || len(c.Commits) > maxCommits {
		c.Truncated = true
		c.Files, c.Commits = c.Files[:min(len(c.Files), maxChangedFiles)], c.Commits[:min(len(c.Commits), maxCommits)]
	}
	return c, nil
}

// sent é o commit em que o servidor tem a branch, sem falar com ele; vazio, não a tem.
func (w Workspace) sent(ctx context.Context, branch string) string {
	if branch == "" || branch == "HEAD" { // fora de uma branch, origin/HEAD é a padrão
		return ""
	}
	out, err := w.git(ctx, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch+"^{commit}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// scpAddress é a forma curta do SSH, "git@servidor:acme/loja".
var scpAddress = regexp.MustCompile(`^(?:[^/@]+@)?([^/:@]+):([^/].*)$`)

// origin é de onde o git lê e para onde envia o origin; vazio, se não há um endereço
// só. A URL pode ter uma credencial, e por isso só o servidor e o caminho saem daqui.
func (w Workspace) origin(ctx context.Context) string {
	out, err := w.git(ctx, "config", "--get-regexp", `^remote\.origin\.(url|pushurl)$`)
	if err != nil {
		return ""
	}
	address := ""
	for line := range strings.Lines(string(out)) {
		_, raw, _ := strings.Cut(strings.TrimSpace(line), " ")
		if m := scpAddress.FindStringSubmatch(raw); m != nil {
			raw = "ssh://" + m[1] + "/" + m[2]
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			return ""
		}
		clean := (&url.URL{Scheme: u.Scheme, Host: strings.ToLower(u.Host), Path: strings.TrimSuffix(strings.TrimRight(u.Path, "/"), ".git")}).String()
		if address != "" && clean != address {
			return ""
		}
		address = clean
	}
	return address
}

// base acha a branch padrão do remoto e o ponto em que a branch atual saiu
// dela. Sem remoto (ou sem commits), compara com HEAD: só o que não foi
// commitado.
func (w Workspace) base(ctx context.Context) (name, mergeBase string) {
	candidates := []string{"origin/main", "origin/master"}
	if out, err := w.git(ctx, "rev-parse", "--abbrev-ref", "origin/HEAD"); err == nil {
		candidates = append([]string{strings.TrimSpace(string(out))}, candidates...)
	}
	for _, ref := range candidates {
		if out, err := w.git(ctx, "merge-base", "HEAD", ref); err == nil {
			return ref, strings.TrimSpace(string(out))
		}
	}
	if _, err := w.git(ctx, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
		return "", "HEAD"
	}
	return "", ""
}

func (w Workspace) commits(ctx context.Context, mergeBase string) ([]Commit, error) {
	commits := []Commit{}
	if mergeBase == "" || mergeBase == "HEAD" {
		return commits, nil
	}
	out, err := w.git(ctx, "log", "--no-merges", "-z", "--format=%H%x1f%cI%x1f%s", "-n", strconv.Itoa(maxCommits+1), mergeBase+"..HEAD")
	if err != nil {
		return nil, err
	}
	for _, rec := range strings.Split(string(out), "\x00") {
		parts := strings.SplitN(strings.TrimSpace(rec), "\x1f", 3)
		if len(parts) != 3 {
			continue
		}
		at, _ := time.Parse(time.RFC3339, parts[1])
		commits = append(commits, Commit{Hash: parts[0], At: at, Subject: cleanDetail(parts[2])})
	}
	return commits, nil
}

// files compara a árvore de trabalho com a base: o que foi commitado e o que
// ainda não foi, juntos.
func (w Workspace) files(ctx context.Context, mergeBase string) ([]FileChange, error) {
	if mergeBase == "" {
		return []FileChange{}, nil
	}
	diff := []string{"diff", "--no-ext-diff", "--no-textconv", "-z", "-M", mergeBase}
	status, err := w.git(ctx, append(diff, "--name-status")...)
	if err != nil {
		return nil, err
	}
	numstat, err := w.git(ctx, append(diff, "--numstat")...)
	if err != nil {
		return nil, err
	}
	files := parseNameStatus(string(status))
	counts := parseNumstat(string(numstat))
	for i, f := range files {
		if n, ok := counts[f.Path]; ok {
			files[i].Added, files[i].Removed, files[i].Binary = n.Added, n.Removed, n.Binary
		}
	}
	return files, nil
}

// parseNameStatus lê "STATUS\0caminho\0" ou, num rename, "R100\0antigo\0novo\0".
func parseNameStatus(out string) []FileChange {
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	files := []FileChange{}
	for i := 0; i+1 < len(fields); i += 2 {
		f := FileChange{Path: fields[i+1], Status: FileModified}
		switch fields[i][0] {
		case 'A':
			f.Status = FileAdded
		case 'D':
			f.Status = FileDeleted
		case 'R', 'C':
			if i+2 >= len(fields) {
				return files
			}
			f.Status, f.OldPath, f.Path = FileRenamed, fields[i+1], fields[i+2]
			i++
		}
		files = append(files, f)
	}
	return files
}

// parseNumstat lê "+\t-\tcaminho\0" ou, num rename, "+\t-\t\0antigo\0novo\0";
// binários vêm com "-" nas contagens.
func parseNumstat(out string) map[string]FileChange {
	counts := map[string]FileChange{}
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	for i := 0; i < len(fields); i++ {
		parts := strings.SplitN(fields[i], "\t", 3)
		if len(parts) != 3 {
			continue
		}
		path := parts[2]
		if path == "" && i+2 < len(fields) {
			path, i = fields[i+2], i+2
		}
		added, errA := strconv.Atoi(parts[0])
		removed, errR := strconv.Atoi(parts[1])
		counts[path] = FileChange{Added: added, Removed: removed, Binary: errA != nil || errR != nil}
	}
	return counts
}

// untracked são os arquivos novos que o git ainda não acompanha (fora os
// ignorados).
func (w Workspace) untracked(ctx context.Context) ([]FileChange, error) {
	// A pasta das ferramentas da plataforma (workspace que virou repositório
	// depois de ligado) não é trabalho do agente.
	out, err := w.git(ctx, "ls-files", "-z", "--others", "--exclude-standard", "--", ".", ":(exclude)"+platformDir)
	if err != nil {
		return nil, err
	}
	files := []FileChange{}
	for _, path := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if path == "" {
			continue
		}
		f := FileChange{Path: path, Status: FileUntracked}
		if len(files) < maxChangedFiles {
			content, binary, _, err := w.readNew(path)
			f.Binary = binary
			if err == nil && !binary {
				f.Added = strings.Count(content, "\n")
				if content != "" && !strings.HasSuffix(content, "\n") {
					f.Added++
				}
			}
		}
		files = append(files, f)
		if len(files) > maxChangedFiles {
			break
		}
	}
	return files, nil
}

// readNew lê um arquivo novo do workspace. Um link não é seguido: apontaria
// para fora do repositório, como a pasta de login do agente.
func (w Workspace) readNew(path string) (content string, binary, truncated bool, err error) {
	full := filepath.Join(w.Dir, path)
	info, err := os.Lstat(full)
	if err != nil {
		return "", false, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(full)
		return "link para " + target + "\n", false, false, err
	}
	if !info.Mode().IsRegular() {
		return "", true, false, nil
	}
	f, err := os.Open(full)
	if err != nil {
		return "", false, false, err
	}
	defer f.Close()
	buf := make([]byte, maxCountedFile+1)
	n, _ := f.Read(buf)
	for n < len(buf) {
		m, err := f.Read(buf[n:])
		n += m
		if err != nil || m == 0 {
			break
		}
	}
	data := buf[:n]
	if bytes.IndexByte(data, 0) >= 0 {
		return "", true, false, nil
	}
	return string(data[:min(len(data), maxCountedFile)]), false, len(data) > maxCountedFile, nil
}

// ErrNotChanged é o pedido de diff de um arquivo que não mudou.
var ErrNotChanged = errors.New("o arquivo não está entre os mudados")

// Diff devolve o diff de um arquivo da lista de mudados: só esses, para o
// pedido não virar leitura de qualquer arquivo da sandbox.
func (w Workspace) Diff(ctx context.Context, path string) (FileDiff, error) {
	summary, err := w.Summary(ctx)
	if err != nil {
		return FileDiff{}, err
	}
	i := slices.IndexFunc(summary.Files, func(f FileChange) bool { return f.Path == path })
	if i < 0 {
		return FileDiff{}, fmt.Errorf("%w: %s", ErrNotChanged, path)
	}
	f := summary.Files[i]
	d := FileDiff{Path: path, Binary: f.Binary}
	if f.Binary {
		return d, nil
	}
	if f.Status == FileUntracked {
		content, binary, truncated, err := w.readNew(path)
		d.Patch, d.Binary, d.Truncated = newFilePatch(path, content), binary, truncated
		return d, err
	}
	_, mergeBase := w.base(ctx)
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "-M", mergeBase, "--"}
	if f.OldPath != "" {
		args = append(args, f.OldPath)
	}
	out, err := w.git(ctx, append(args, path)...)
	if err != nil {
		return d, err
	}
	d.Patch = strings.ToValidUTF8(string(out[:min(len(out), maxPatch)]), "\uFFFD")
	d.Truncated = len(out) > maxPatch
	return d, nil
}

// newFilePatch monta o diff de um arquivo novo, no formato do git.
func newFilePatch(path, content string) string {
	if content == "" {
		return ""
	}
	lines := strings.SplitAfter(strings.TrimSuffix(content, "\n"), "\n")
	var b strings.Builder
	fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", path, len(lines))
	for _, l := range lines {
		b.WriteString("+" + strings.TrimSuffix(l, "\n") + "\n")
	}
	return b.String()
}
