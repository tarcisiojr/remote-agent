package controlplane

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Memory é uma nota de aprendizado dos agentes. Cada pessoa tem as suas: o que
// um agente escreve pode vir de conteúdo não confiável, e não deve chegar aos
// agentes de outra.
type Memory struct {
	ID      string `json:"id"`
	OwnerID string `json:"-"`
	// Repo é o repositório da nota (servidor/grupo/projeto); vazio vale para todos.
	Repo    string `json:"repo"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Content string `json:"content,omitempty"`
	// ByAgent diz se a versão atual foi escrita por um agente.
	ByAgent   bool      `json:"byAgent"`
	SandboxID string    `json:"sandboxId,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Limites da memória: notas curtas, para o agente ler só o que precisa.
const (
	maxMemoryTitle     = 80
	maxMemorySummary   = 200
	maxMemoryContent   = 4000
	maxMemoriesPerRepo = 200
	// maxMemoryIndex limita quantas notas o agente vê por consulta.
	maxMemoryIndex = 40
)

// secretPattern reconhece os formatos de credencial mais comuns.
var secretPattern = regexp.MustCompile(`glpat-[\w-]{10}|gh[pousr]_\w{20}|github_pat_\w{20}|sk-ant-[\w-]{10}|AKIA[0-9A-Z]{16}|xox[abprs]-[\w-]{10}|-----BEGIN [A-Z ]*PRIVATE KEY`)

// RepoKey identifica um repositório sem depender de como a URL foi escrita.
func RepoKey(repoURL string) string {
	u, err := url.Parse(strings.TrimSpace(repoURL))
	if err != nil || u.Host == "" {
		return ""
	}
	path := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	if path == "" {
		return ""
	}
	return strings.ToLower(u.Hostname() + "/" + path)
}

// SaveMemoryRequest cria uma nota ou, com ID, troca o conteúdo dela.
type SaveMemoryRequest struct {
	ID      string `json:"-"`
	RepoURL string `json:"repoUrl"` // só na criação; vazio vale para todos
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Content string `json:"content"`
}

func (r *SaveMemoryRequest) validate() error {
	r.Title = strings.Join(strings.Fields(r.Title), " ")
	r.Summary = strings.Join(strings.Fields(r.Summary), " ")
	r.Content = strings.TrimSpace(strings.ReplaceAll(r.Content, "\r\n", "\n"))
	for _, f := range []struct {
		name, text string
		limit      int
	}{{"título", r.Title, maxMemoryTitle}, {"resumo", r.Summary, maxMemorySummary}, {"conteúdo", r.Content, maxMemoryContent}} {
		if f.text == "" || utf8.RuneCountInString(f.text) > f.limit {
			return fmt.Errorf("%w: informe o %s, com até %d caracteres", ErrInvalidInput, f.name, f.limit)
		}
	}
	all := r.Title + "\n" + r.Summary + "\n" + r.Content
	if strings.ContainsFunc(all, hiddenRune) {
		return fmt.Errorf("%w: o texto tem caracteres invisíveis ou de controle", ErrInvalidInput)
	}
	if secretPattern.MatchString(all) {
		return fmt.Errorf("%w: a nota parece conter uma credencial; guarde-a em Variáveis de ambiente", ErrInvalidInput)
	}
	return nil
}

// MemoryEnabled informa se os agentes da pessoa usam a memória.
func (s *Service) MemoryEnabled(ctx context.Context, user User) (bool, error) {
	return s.store.MemoryEnabled(ctx, user.ID)
}

// SetMemoryEnabled liga ou desliga a memória. Desligar não apaga as notas.
func (s *Service) SetMemoryEnabled(ctx context.Context, user User, on bool) error {
	if err := s.store.SetMemoryEnabled(ctx, user.ID, on); err != nil {
		return err
	}
	action := "memory.disable"
	if on {
		action = "memory.enable"
	}
	s.Audit(ctx, user, action, user.Email, "")
	return nil
}

// Memories lista as notas da pessoa, sem o conteúdo.
func (s *Service) Memories(ctx context.Context, user User) ([]Memory, error) {
	list, err := s.store.ListMemories(ctx, user.ID)
	for i := range list {
		list[i].Content = ""
	}
	return list, err
}

// Memory devolve uma nota da pessoa, com o conteúdo.
func (s *Service) Memory(ctx context.Context, user User, id string) (Memory, error) {
	list, err := s.store.ListMemories(ctx, user.ID)
	if err != nil {
		return Memory{}, err
	}
	i := slices.IndexFunc(list, func(m Memory) bool { return m.ID == id })
	if i < 0 {
		return Memory{}, ErrNotFound
	}
	return list[i], nil
}

// SaveMemory cria ou edita uma nota pela interface.
func (s *Service) SaveMemory(ctx context.Context, user User, req SaveMemoryRequest) (Memory, error) {
	if err := req.validate(); err != nil {
		return Memory{}, err
	}
	m := Memory{ID: req.ID, OwnerID: user.ID, Title: req.Title, Summary: req.Summary, Content: req.Content}
	if req.ID == "" && strings.TrimSpace(req.RepoURL) != "" {
		if err := validateRepo(CreateSandboxRequest{RepoURL: req.RepoURL}); err != nil {
			return Memory{}, err
		}
		if m.Repo = RepoKey(req.RepoURL); m.Repo == "" {
			return Memory{}, fmt.Errorf("%w: informe o endereço completo do repositório", ErrInvalidInput)
		}
	}
	return s.putMemory(ctx, user, m)
}

func (s *Service) putMemory(ctx context.Context, owner User, m Memory) (Memory, error) {
	action, err := "memory.update", error(nil)
	if m.ID == "" {
		action = "memory.create"
		m, err = s.createMemory(ctx, m)
	} else {
		err = s.store.UpdateMemory(ctx, m)
	}
	if errors.Is(err, ErrConflict) {
		return Memory{}, fmt.Errorf("%w: já existe uma nota com este título; atualize-a", ErrConflict)
	}
	if err != nil {
		return Memory{}, err
	}
	s.Audit(ctx, owner, action, m.ID, m.Title)
	return s.Memory(ctx, owner, m.ID)
}

func (s *Service) createMemory(ctx context.Context, m Memory) (Memory, error) {
	list, err := s.store.ListMemories(ctx, m.OwnerID)
	if err != nil {
		return m, err
	}
	same := 0
	for _, o := range list {
		if o.Repo == m.Repo {
			same++
		}
	}
	if same >= maxMemoriesPerRepo {
		return m, fmt.Errorf("%w: o limite é de %d notas por repositório; atualize uma que já existe", ErrInvalidInput, maxMemoriesPerRepo)
	}
	suffix, err := randomHex(8)
	if err != nil {
		return m, err
	}
	m.ID = "mem-" + suffix
	return m, s.store.CreateMemory(ctx, m)
}

// DeleteMemory apaga uma nota da pessoa.
func (s *Service) DeleteMemory(ctx context.Context, user User, id string) error {
	if err := s.store.DeleteMemory(ctx, user.ID, id); err != nil {
		return err
	}
	s.Audit(ctx, user, "memory.delete", id, "")
	return nil
}

// AgentMemory é a memória vista de uma sandbox: as notas gerais e as do
// repositório dela. As de outros repositórios não aparecem.
type AgentMemory struct {
	Enabled bool
	Repo    string
	Notes   []Memory
	owner   User
}

// AgentMemory devolve as notas que o agente da sandbox pode ler.
func (s *Service) AgentMemory(ctx context.Context, sandboxID string) (AgentMemory, error) {
	sb, owner, err := s.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return AgentMemory{}, err
	}
	out := AgentMemory{Repo: RepoKey(sb.RepoURL), owner: owner}
	if out.Enabled, err = s.store.MemoryEnabled(ctx, owner.ID); err != nil || !out.Enabled {
		return out, err
	}
	list, err := s.store.ListMemories(ctx, owner.ID)
	for _, m := range list {
		if m.Repo == "" || m.Repo == out.Repo {
			out.Notes = append(out.Notes, m)
		}
	}
	return out, err
}

// Find procura as notas que têm todas as palavras, as do repositório primeiro.
// total conta também as que ficaram de fora do limite.
func (a AgentMemory) Find(query string) (notes []Memory, total int) {
	words := strings.Fields(strings.ToLower(query))
	for _, m := range a.Notes {
		text := strings.ToLower(m.Title + "\n" + m.Summary + "\n" + m.Content)
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
			notes = append(notes, m)
		}
	}
	slices.SortStableFunc(notes, func(x, y Memory) int { return strings.Compare(y.Repo, x.Repo) })
	return notes[:min(len(notes), maxMemoryIndex)], len(notes)
}

// Get devolve uma das notas visíveis.
func (a AgentMemory) Get(id string) (Memory, error) {
	i := slices.IndexFunc(a.Notes, func(m Memory) bool { return m.ID == id })
	if i < 0 {
		return Memory{}, fmt.Errorf("%w: nota %q", ErrNotFound, id)
	}
	return a.Notes[i], nil
}

// AgentSaveMemory grava o que o agente aprendeu. general vale para todos os
// repositórios; senão, a nota fica no repositório da sandbox.
func (s *Service) AgentSaveMemory(ctx context.Context, sandboxID string, general bool, req SaveMemoryRequest) (Memory, error) {
	mem, err := s.AgentMemory(ctx, sandboxID)
	if err != nil {
		return Memory{}, err
	}
	if !mem.Enabled {
		return Memory{}, fmt.Errorf("%w: a memória está desligada nas configurações", ErrConflict)
	}
	if err := req.validate(); err != nil {
		return Memory{}, err
	}
	if err := s.refuseSecrets(ctx, mem.owner, req); err != nil {
		return Memory{}, err
	}
	m := Memory{
		ID: req.ID, OwnerID: mem.owner.ID, Title: req.Title, Summary: req.Summary, Content: req.Content,
		ByAgent: true, SandboxID: sandboxID,
	}
	if req.ID != "" {
		old, err := mem.Get(req.ID)
		if err != nil {
			return Memory{}, err
		}
		if !old.ByAgent {
			return Memory{}, fmt.Errorf("%w: a pessoa escreveu ou editou esta nota; crie outra se algo mudou", ErrConflict)
		}
	} else if !general {
		if mem.Repo == "" {
			return Memory{}, fmt.Errorf("%w: esta sandbox não tem repositório; use o escopo general", ErrInvalidInput)
		}
		m.Repo = mem.Repo
	}
	return s.putMemory(ctx, mem.owner, m)
}

// minSecretLength evita recusar notas por valores curtos e comuns ("true", "8080").
const minSecretLength = 8

// refuseSecrets impede que o valor de uma variável da pessoa vá para uma nota.
func (s *Service) refuseSecrets(ctx context.Context, owner User, req SaveMemoryRequest) error {
	if s.secrets == nil {
		return nil
	}
	vars, err := s.secrets.Env(ctx, owner.ID)
	if err != nil {
		return fmt.Errorf("lendo as variáveis do usuário: %w", err)
	}
	for name, value := range vars {
		if len(value) >= minSecretLength && strings.Contains(req.Title+"\n"+req.Summary+"\n"+req.Content, value) {
			return fmt.Errorf("%w: a nota contém o valor de %s; cite só o nome da variável", ErrInvalidInput, name)
		}
	}
	return nil
}
