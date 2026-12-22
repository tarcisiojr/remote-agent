package agentd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/protocol"
	"remote-agents/internal/tlsconf"
)

const (
	profileTimeout  = 8 * time.Second
	profileAttempts = 3
	// staged marca as pastas em montagem. Nenhuma skill começa com ponto.
	staged = ".novo-"
)

// errNoProfiles é a resposta de um Relay ou control plane sem perfis.
var errNoProfiles = errors.New("a plataforma não tem perfis")

// Profiles busca o perfil da sandbox na plataforma e o aplica: as instruções
// vão para o ContextFile e as skills, para pastas só da plataforma. Nada fora
// delas é tocado, nem as skills do repositório ou as da pessoa.
type Profiles struct {
	RelayURL string
	RelayCA  string
	Token    string
	Context  *ContextFile
	// Dirs são as pastas de skills. Tudo o que estiver nelas é da plataforma.
	Dirs []string
	// Index é a pasta citada nas instruções quando o agente não conhece skills;
	// vazia, ele as acha sozinho.
	Index string
	// SavedPath guarda as últimas instruções, para a partida sem rede.
	SavedPath string
	Log       *slog.Logger
	Backoff   Backoff

	mu sync.Mutex // uma aplicação por vez
}

// Start aplica o perfil antes das primeiras sessões. Se a plataforma não
// responder, a sandbox segue com o último perfil aplicado e as tentativas
// continuam em segundo plano.
func (p *Profiles) Start(ctx context.Context) {
	err := p.Apply(ctx)
	for i := 1; i < profileAttempts && retryProfile(ctx, err); i++ {
		p.sleep(ctx)
		err = p.Apply(ctx)
	}
	if err == nil {
		return
	}
	p.Log.Warn("perfil não aplicado; a sandbox segue sem as mudanças dele", "erro", err)
	if saved, readErr := os.ReadFile(p.SavedPath); readErr == nil {
		if err := p.Context.SetProfile(string(saved)); err != nil {
			p.Log.Warn("instruções do último perfil não aplicadas", "erro", err)
		}
	}
	go func() {
		for retryProfile(ctx, err) {
			p.sleep(ctx)
			err = p.Apply(ctx)
		}
	}()
}

func retryProfile(ctx context.Context, err error) bool {
	return err != nil && ctx.Err() == nil && !errors.Is(err, errNoProfiles)
}

func (p *Profiles) sleep(ctx context.Context) {
	select {
	case <-ctx.Done():
	case <-time.After(p.Backoff.Next()):
	}
}

// Apply busca o perfil de agora, aplica-o e conta o resultado à plataforma. As
// sessões abertas continuam com o que leram ao começar.
func (p *Profiles) Apply(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, profileTimeout)
	defer cancel()
	profile, err := p.fetch(ctx)
	if err == nil {
		err = p.install(profile)
	}
	if errors.Is(err, errNoProfiles) {
		return err
	}
	result := protocol.ProfileResult{Hash: profile.Hash}
	if err != nil {
		result.Error = strings.ToValidUTF8(err.Error(), "")
		if len(result.Error) > protocol.MaxProfileError {
			result.Error = strings.ToValidUTF8(result.Error[:protocol.MaxProfileError], "")
		}
	}
	if _, reportErr := p.call(ctx, http.MethodPost, result); reportErr != nil {
		p.Log.Warn("a plataforma não registrou o resultado do perfil", "erro", reportErr)
	}
	return err
}

func (p *Profiles) fetch(ctx context.Context) (protocol.Profile, error) {
	data, err := p.call(ctx, http.MethodGet, nil)
	if err != nil {
		return protocol.Profile{}, err
	}
	var profile protocol.Profile
	if err := json.Unmarshal(data, &profile); err != nil {
		return protocol.Profile{}, fmt.Errorf("lendo o perfil: %w", err)
	}
	if err := profile.Check(); err != nil {
		return protocol.Profile{}, err
	}
	return profile, nil
}

func (p *Profiles) call(ctx context.Context, method string, body any) ([]byte, error) {
	u, err := relayHTTPURL(p.RelayURL)
	if err != nil {
		return nil, err
	}
	var sent io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		sent = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.JoinPath(protocol.AgentProfilePath).String(), sent)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.Token)
	req.Header.Set("Content-Type", "application/json")
	transport, err := tlsconf.Transport(p.RelayCA)
	if err != nil {
		return nil, err
	}
	defer transport.CloseIdleConnections()
	resp, err := (&http.Client{Transport: transport}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("falando com a plataforma: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, protocol.MaxProfileSize+1))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, errNoProfiles
	case resp.StatusCode >= http.StatusMultipleChoices:
		return nil, fmt.Errorf("a plataforma respondeu %d ao pedido do perfil", resp.StatusCode)
	case err != nil:
		return nil, fmt.Errorf("recebendo o perfil: %w", err)
	case len(data) > protocol.MaxProfileSize:
		return nil, errors.New("o perfil passa do tamanho aceito")
	}
	return data, nil
}

// install deixa a sandbox com este perfil, e só com ele.
func (p *Profiles) install(profile protocol.Profile) error {
	var errs []error
	for _, dir := range p.Dirs {
		if err := syncSkills(dir, profile.Skills); err != nil {
			errs = append(errs, fmt.Errorf("gravando as skills em %s: %w", dir, err))
		}
	}
	text := profile.Instructions
	if p.Index != "" && len(profile.Skills) > 0 {
		text = JoinNote(text, skillIndex(p.Index, profile.Skills))
	}
	errs = append(errs, p.Context.SetProfile(text))
	if p.SavedPath != "" {
		errs = append(errs, os.WriteFile(p.SavedPath, []byte(text), 0o600))
	}
	return errors.Join(errs...)
}

// skillIndex apresenta as skills a um agente que não as procura sozinho.
func skillIndex(dir string, skills []protocol.ProfileSkill) string {
	lines := []string{"Antes de uma tarefa que combine com uma destas descrições, leia o arquivo indicado e siga o que ele diz:", ""}
	for _, s := range skills {
		lines = append(lines, fmt.Sprintf("- %s: %s (%s)", s.Name, s.Description, path.Join(dir, s.Name, "SKILL.md")))
	}
	return strings.Join(lines, "\n")
}

// syncSkills deixa dir com exatamente estas skills. Cada uma é montada ao lado
// e trocada de uma vez: quem lê vê a versão antiga ou a nova. Tudo passa por
// os.Root, que não segue para fora um link plantado na pasta.
func syncSkills(dir string, skills []protocol.ProfileSkill) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) && len(skills) == 0 {
		return nil
	}
	if err != nil {
		return fmt.Errorf("esta sandbox não tem a pasta das skills; crie outra: %w", err)
	}
	if !info.IsDir() {
		return errors.New("a pasta das skills foi trocada por outra coisa")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	keep := map[string]bool{}
	var errs []error
	for _, s := range skills {
		keep[s.Name] = true
		if err := putSkill(root, s); err != nil {
			errs = append(errs, fmt.Errorf("skill %s: %w", s.Name, err))
		}
	}
	// O que saiu do perfil, sobras de uma queda e o que alguém pôs aqui à mão.
	entries, err := fs.ReadDir(root.FS(), ".")
	errs = append(errs, err)
	for _, e := range entries {
		if !keep[e.Name()] {
			errs = append(errs, root.RemoveAll(e.Name()))
		}
	}
	return errors.Join(errs...)
}

func putSkill(root *os.Root, s protocol.ProfileSkill) error {
	next := staged + s.Name
	if err := root.RemoveAll(next); err != nil {
		return err
	}
	for name, text := range s.Files {
		target := filepath.Join(next, filepath.FromSlash(name))
		if err := root.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if strings.HasPrefix(text, "#!") {
			mode = 0o755
		}
		if err := root.WriteFile(target, []byte(text), mode); err != nil {
			return err
		}
	}
	if err := root.RemoveAll(s.Name); err != nil {
		return err
	}
	return root.Rename(next, s.Name)
}
