// Package memory guarda o que os agentes aprendem, uma memória por pessoa, e as
// notas que as pessoas escrevem para o time.
package memory

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
)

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
var secretPattern = regexp.MustCompile(`rat_[0-9a-f]{20}|whsec_[\w+/]{20}|glpat-[\w-]{10}|gh[pousr]_\w{20}|github_pat_\w{20}|sk-ant-[\w-]{10}|AKIA[0-9A-Z]{16}|xox[abprs]-[\w-]{10}|-----BEGIN [A-Z ]*PRIVATE KEY`)

// Service guarda o que os agentes aprendem, por pessoa.
type Service struct {
	store     cp.MemoryStore
	sandboxes *cp.Service
	secrets   cp.UserSecrets
}

// New cria o serviço. secrets pode ser nil: as notas não são
// comparadas com as variáveis da pessoa.
func New(store cp.MemoryStore, sandboxes *cp.Service, secrets cp.UserSecrets) *Service {
	return &Service{store: store, sandboxes: sandboxes, secrets: secrets}
}

// SaveRequest cria uma nota ou, com ID, troca o conteúdo dela.
type SaveRequest struct {
	ID      string `json:"-"`
	RepoURL string `json:"repoUrl"` // só na criação; vazio vale para todos
	TeamID  string `json:"teamId"`  // só na criação; vazio é pessoal
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Content string `json:"content"`
}

func (r *SaveRequest) validate() error {
	r.Title = strings.Join(strings.Fields(r.Title), " ")
	r.Summary = strings.Join(strings.Fields(r.Summary), " ")
	r.Content = strings.TrimSpace(strings.ReplaceAll(r.Content, "\r\n", "\n"))
	for _, f := range []struct {
		name, text string
		limit      int
	}{{"título", r.Title, maxMemoryTitle}, {"resumo", r.Summary, maxMemorySummary}, {"conteúdo", r.Content, maxMemoryContent}} {
		if f.text == "" || utf8.RuneCountInString(f.text) > f.limit {
			return fmt.Errorf("%w: informe o %s, com até %d caracteres", cp.ErrInvalidInput, f.name, f.limit)
		}
	}
	all := r.Title + "\n" + r.Summary + "\n" + r.Content
	if strings.ContainsFunc(all, cp.HiddenRune) {
		return fmt.Errorf("%w: o texto tem caracteres invisíveis ou de controle", cp.ErrInvalidInput)
	}
	if secretPattern.MatchString(all) {
		return fmt.Errorf("%w: a nota parece conter uma credencial; guarde-a em Variáveis de ambiente", cp.ErrInvalidInput)
	}
	return nil
}

// Enabled informa se os agentes da pessoa usam a memória.
func (s *Service) Enabled(ctx context.Context, user cp.User) (bool, error) {
	return s.store.MemoryEnabled(ctx, user.ID)
}

// SetEnabled liga ou desliga a memória. Desligar não apaga as notas.
func (s *Service) SetEnabled(ctx context.Context, user cp.User, on bool) error {
	if err := s.store.SetMemoryEnabled(ctx, user.ID, on); err != nil {
		return err
	}
	action := "memory.disable"
	if on {
		action = "memory.enable"
	}
	s.sandboxes.Audit(ctx, user, action, user.Email, "")
	return nil
}

// List lista as notas da pessoa e as dos times dela, sem o conteúdo.
func (s *Service) List(ctx context.Context, user cp.User) ([]cp.Memory, error) {
	list, err := s.store.ListMemories(ctx, cp.ReachOf(user, cp.ViewMemory))
	for i := range list {
		list[i].Content = ""
	}
	return list, err
}

// Get devolve uma nota que a pessoa vê, com o conteúdo.
func (s *Service) Get(ctx context.Context, user cp.User, id string) (cp.Memory, error) {
	return s.note(ctx, user, cp.ViewMemory, id)
}

// note devolve a nota se a pessoa puder fazer a ação nela.
func (s *Service) note(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Memory, error) {
	m, err := s.store.GetMemory(ctx, id)
	if err == nil {
		err = cp.Authorize(user, action, m.Resource())
	}
	if err != nil {
		return cp.Memory{}, err
	}
	return m, nil
}

// Save cria ou edita uma nota pela interface.
func (s *Service) Save(ctx context.Context, user cp.User, req SaveRequest) (cp.Memory, error) {
	if err := req.validate(); err != nil {
		return cp.Memory{}, err
	}
	m := cp.Memory{ID: req.ID, OwnerID: user.ID, TeamID: req.TeamID, Title: req.Title, Summary: req.Summary, Content: req.Content}
	if req.ID != "" {
		old, err := s.note(ctx, user, cp.EditMemory, req.ID)
		if err != nil {
			return cp.Memory{}, err
		}
		m.OwnerID, m.TeamID = old.OwnerID, old.TeamID
	} else if err := cp.CheckUse(user, req.TeamID); err != nil {
		return cp.Memory{}, err
	}
	if req.ID == "" && strings.TrimSpace(req.RepoURL) != "" {
		if err := cp.ValidateRepoURL(req.RepoURL); err != nil {
			return cp.Memory{}, err
		}
		if m.Repo = cp.RepoKey(req.RepoURL); m.Repo == "" {
			return cp.Memory{}, fmt.Errorf("%w: informe o endereço completo do repositório", cp.ErrInvalidInput)
		}
	}
	return s.put(ctx, user, m)
}

func (s *Service) put(ctx context.Context, actor cp.User, m cp.Memory) (cp.Memory, error) {
	action, err := "memory.update", error(nil)
	if m.ID == "" {
		action = "memory.create"
		m, err = s.create(ctx, m)
	} else {
		err = s.store.UpdateMemory(ctx, m)
	}
	if errors.Is(err, cp.ErrConflict) {
		return cp.Memory{}, fmt.Errorf("%w: já existe uma nota com este título; atualize-a", cp.ErrConflict)
	}
	if err != nil {
		return cp.Memory{}, err
	}
	s.sandboxes.Audit(ctx, actor, action, m.ID, m.Title)
	return s.Get(ctx, actor, m.ID)
}

func (s *Service) create(ctx context.Context, m cp.Memory) (cp.Memory, error) {
	list, err := s.store.ListMemories(ctx, cp.OwnedBy(m.OwnerID))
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
		return m, fmt.Errorf("%w: o limite é de %d notas por repositório; atualize uma que já existe", cp.ErrInvalidInput, maxMemoriesPerRepo)
	}
	m.ID = ids.New("mem-")
	return m, s.store.CreateMemory(ctx, m)
}

// Delete apaga uma nota.
func (s *Service) Delete(ctx context.Context, user cp.User, id string) error {
	m, err := s.note(ctx, user, cp.DeleteMemory, id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteMemory(ctx, m.OwnerID, id); err != nil {
		return err
	}
	s.sandboxes.Audit(ctx, user, "memory.delete", id, "")
	return nil
}

// AgentView é a memória vista de uma sandbox: as notas gerais e as do
// repositório dela, entre as pessoais do dono e as do time da sandbox. As de
// outros repositórios e as de outros times não aparecem.
type AgentView struct {
	Enabled bool
	Repo    string
	Notes   []cp.Memory
	owner   cp.User
}

// ForAgent devolve as notas que o agente da sandbox pode ler.
func (s *Service) ForAgent(ctx context.Context, sandboxID string) (AgentView, error) {
	sb, owner, err := s.sandboxes.AgentSandbox(ctx, sandboxID)
	if err != nil {
		return AgentView{}, err
	}
	out := AgentView{Repo: cp.RepoKey(sb.RepoURL), owner: owner}
	if out.Enabled, err = s.store.MemoryEnabled(ctx, owner.ID); err != nil || !out.Enabled {
		return out, err
	}
	list, err := s.store.ListMemories(ctx, cp.ReachOf(owner, cp.ViewMemory))
	for _, m := range list {
		if (m.TeamID == "" || m.TeamID == sb.TeamID) && (m.Repo == "" || m.Repo == out.Repo) {
			out.Notes = append(out.Notes, m)
		}
	}
	return out, err
}

// Find procura as notas que têm todas as palavras, as do repositório primeiro.
// total conta também as que ficaram de fora do limite.
func (a AgentView) Find(query string) (notes []cp.Memory, total int) {
	words := strings.Fields(strings.ToLower(query))
	for _, m := range a.Notes {
		text := strings.ToLower(m.Title + "\n" + m.Summary + "\n" + m.Content)
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
			notes = append(notes, m)
		}
	}
	slices.SortStableFunc(notes, func(x, y cp.Memory) int { return strings.Compare(y.Repo, x.Repo) })
	return notes[:min(len(notes), maxMemoryIndex)], len(notes)
}

// Get devolve uma das notas visíveis.
func (a AgentView) Get(id string) (cp.Memory, error) {
	i := slices.IndexFunc(a.Notes, func(m cp.Memory) bool { return m.ID == id })
	if i < 0 {
		return cp.Memory{}, fmt.Errorf("%w: nota %q", cp.ErrNotFound, id)
	}
	return a.Notes[i], nil
}

// AgentSave grava o que o agente aprendeu. general vale para todos os
// repositórios; senão, a nota fica no repositório da sandbox.
func (s *Service) AgentSave(ctx context.Context, sandboxID string, general bool, req SaveRequest) (cp.Memory, error) {
	mem, err := s.ForAgent(ctx, sandboxID)
	if err != nil {
		return cp.Memory{}, err
	}
	if !mem.Enabled {
		return cp.Memory{}, fmt.Errorf("%w: a memória está desligada nas configurações", cp.ErrConflict)
	}
	if err := req.validate(); err != nil {
		return cp.Memory{}, err
	}
	if err := s.refuseSecrets(ctx, mem.owner, req); err != nil {
		return cp.Memory{}, err
	}
	m := cp.Memory{
		ID: req.ID, OwnerID: mem.owner.ID, Title: req.Title, Summary: req.Summary, Content: req.Content,
		ByAgent: true, SandboxID: sandboxID,
	}
	if req.ID != "" {
		old, err := mem.Get(req.ID)
		if err != nil {
			return cp.Memory{}, err
		}
		if !old.ByAgent {
			return cp.Memory{}, fmt.Errorf("%w: a pessoa escreveu ou editou esta nota; crie outra se algo mudou", cp.ErrConflict)
		}
	} else if !general {
		if mem.Repo == "" {
			return cp.Memory{}, fmt.Errorf("%w: esta sandbox não tem repositório; use o escopo general", cp.ErrInvalidInput)
		}
		m.Repo = mem.Repo
	}
	return s.put(ctx, mem.owner, m)
}

// minSecretLength evita recusar notas por valores curtos e comuns ("true", "8080").
const minSecretLength = 8

// refuseSecrets impede que o valor de uma variável da pessoa vá para uma nota.
func (s *Service) refuseSecrets(ctx context.Context, owner cp.User, req SaveRequest) error {
	if s.secrets == nil {
		return nil
	}
	vars, err := s.secrets.Env(ctx, owner.ID)
	if err != nil {
		return fmt.Errorf("lendo as variáveis do usuário: %w", err)
	}
	for name, value := range vars {
		if len(value) >= minSecretLength && strings.Contains(req.Title+"\n"+req.Summary+"\n"+req.Content, value) {
			return fmt.Errorf("%w: a nota contém o valor de %s; cite só o nome da variável", cp.ErrInvalidInput, name)
		}
	}
	return nil
}
