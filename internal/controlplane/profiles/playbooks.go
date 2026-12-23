package profiles

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	cp "remote-agents/internal/controlplane"
)

// PlaybookRequest é o playbook que a pessoa salva.
type PlaybookRequest struct {
	Playbook cp.Playbook `json:"playbook"`
	// Version é a que ela estava editando; não se usa ao criar.
	Version int `json:"version"`
}

// UsablePlaybook é um playbook que a pessoa pode escolher, com o conteúdo.
type UsablePlaybook struct {
	cp.ProfileItem
	Playbook cp.Playbook `json:"playbook"`
}

// CreatePlaybook põe um playbook novo no perfil.
func (s *Service) CreatePlaybook(ctx context.Context, user cp.User, ref cp.ProfileRef, p cp.Playbook) (cp.ProfileItem, error) {
	if err := authorize(user, ref, cp.WriteProfile); err != nil {
		return cp.ProfileItem{}, err
	}
	return s.savePlaybook(ctx, user, cp.ProfileItem{ProfileRef: ref, Kind: cp.ProfilePlaybook, Enabled: true}, p, "")
}

// UpdatePlaybook grava uma versão nova. O que roda sozinho continua na versão dele.
func (s *Service) UpdatePlaybook(ctx context.Context, user cp.User, id string, req PlaybookRequest) (cp.ProfileItem, error) {
	i, err := s.item(ctx, user, cp.WriteProfile, id, 0)
	switch {
	case err != nil:
		return cp.ProfileItem{}, err
	case i.Kind != cp.ProfilePlaybook:
		return cp.ProfileItem{}, cp.ErrNotFound
	case i.Version != req.Version:
		return cp.ProfileItem{}, cp.ErrProfileStale
	}
	return s.savePlaybook(ctx, user, i, req.Playbook, "")
}

func (s *Service) savePlaybook(ctx context.Context, user cp.User, item cp.ProfileItem, p cp.Playbook, action string) (cp.ProfileItem, error) {
	policy, err := s.effectivePolicy(ctx, item.TeamID)
	if err != nil {
		return cp.ProfileItem{}, err
	}
	if item.Level == cp.ProfilePerson && !policy.PersonalPlaybooks {
		return cp.ProfileItem{}, errNoPersonalPlaybooks
	}
	if p, err = p.Clean(); err != nil {
		return cp.ProfileItem{}, err
	}
	item.Name, item.Description, item.Files, item.Size = p.Name, p.Description, p.Files(), 0
	for name, text := range item.Files {
		if cp.LooksLikeSecret(text) {
			return cp.ProfileItem{}, invalid("o playbook parece conter uma credencial; guarde-a em Variáveis de ambiente e cite só o nome")
		}
		item.Size += len(name) + len(text)
	}
	return s.put(ctx, user, item, policy, action)
}

var errNoPersonalPlaybooks = fmt.Errorf("%w: as regras da organização ou do time não aceitam playbooks pessoais", cp.ErrInvalidInput)

// errOtherTeam recusa levar o playbook de um time para fora dele: quem vê a sandbox ou
// o gatilho leria um texto que não é do time dela.
var errOtherTeam = fmt.Errorf("%w: este playbook é de um time e só vale no que é dele", cp.ErrInvalidInput)

// Playbook é o playbook na versão pedida (zero: a em vigor), se a pessoa puder usá-lo
// no time (vazio: no que é só dela, onde o de um time também não vale).
func (s *Service) Playbook(ctx context.Context, user cp.User, id string, version int, teamID string) (cp.Playbook, error) {
	i, err := s.item(ctx, user, cp.ReadProfile, id, version)
	if err != nil {
		return cp.Playbook{}, err
	}
	switch i.Level {
	case cp.ProfileTeam:
		if i.TeamID != teamID {
			return cp.Playbook{}, errOtherTeam
		}
	case cp.ProfilePerson:
		policy, err := s.effectivePolicy(ctx, teamID)
		if err != nil {
			return cp.Playbook{}, err
		}
		if !policy.PersonalPlaybooks {
			return cp.Playbook{}, errNoPersonalPlaybooks
		}
	}
	return cp.PlaybookOf(i)
}

// Playbooks lista os que a pessoa pode escolher: os dela, os dos times e os da
// organização.
func (s *Service) Playbooks(ctx context.Context, user cp.User) ([]UsablePlaybook, error) {
	policy, err := s.store.ProfilePolicy(ctx)
	if err != nil {
		return nil, err
	}
	refs := []cp.ProfileRef{}
	if policy.PersonalPlaybooks {
		refs = append(refs, RefOf(user, Mine))
	}
	for _, m := range user.Teams {
		refs = append(refs, cp.ProfileRef{Level: cp.ProfileTeam, TeamID: m.TeamID})
	}
	refs = append(refs, cp.ProfileRef{Level: cp.ProfileOrg})
	refs = slices.DeleteFunc(refs, func(r cp.ProfileRef) bool { return authorize(user, r, cp.ReadProfile) != nil })
	items, err := s.store.ListProfileItems(ctx, refs, true)
	if err != nil {
		return nil, err
	}
	out := []UsablePlaybook{}
	for _, i := range items {
		if i.Kind != cp.ProfilePlaybook {
			continue
		}
		p, err := cp.PlaybookOf(i)
		if err != nil {
			return nil, err
		}
		i.Files = nil
		out = append(out, UsablePlaybook{i, p})
	}
	return out, nil
}

// RenderRequest preenche um playbook.
type RenderRequest struct {
	// Version zero é a em vigor.
	Version int               `json:"version"`
	Values  map[string]string `json:"values"`
	TeamID  string            `json:"teamId"`
}

// Render mostra o pedido pronto, sem enviar nada.
func (s *Service) Render(ctx context.Context, user cp.User, id string, req RenderRequest) (string, error) {
	p, err := s.Playbook(ctx, user, id, req.Version, req.TeamID)
	if err != nil {
		return "", err
	}
	text, err := p.Render(req.Values, nil)
	if err != nil {
		return "", err
	}
	return text, cp.CheckFirstPrompt(text)
}

// CountUse soma um uso. O que a pessoa pediu já aconteceu: uma falha fica no registro.
func (s *Service) CountUse(ctx context.Context, id string) {
	if err := s.store.CountPlaybookUse(ctx, id); err != nil && !errors.Is(err, cp.ErrNotFound) {
		s.log.WarnContext(ctx, "o uso do playbook não foi contado", "playbook", id, "erro", err)
	}
}

// PlaybookUse é um gatilho ou agendamento que usa um playbook.
type PlaybookUse struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RepoURL  string `json:"repoUrl"`
	Schedule bool   `json:"schedule"`
	Version  int    `json:"version"`
}

// PlaybookUses diz onde um playbook está em uso.
type PlaybookUses struct {
	Uses []PlaybookUse `json:"uses"`
	// Others é quantos mais o usam, sem que quem pediu possa vê-los.
	Others int `json:"others"`
}

// PlaybookUses mostra o que roda sozinho com o playbook.
func (s *Service) PlaybookUses(ctx context.Context, user cp.User, id string) (PlaybookUses, error) {
	out := PlaybookUses{Uses: []PlaybookUse{}}
	i, err := s.item(ctx, user, cp.ReadProfile, id, 0)
	if err != nil {
		return out, err
	}
	if i.Kind != cp.ProfilePlaybook {
		return out, cp.ErrNotFound
	}
	list, err := s.store.PlaybookTriggers(ctx, id)
	if err != nil {
		return out, err
	}
	for _, t := range list {
		if !cp.Can(user, cp.ViewTrigger, t.Resource()) {
			out.Others++
			continue
		}
		out.Uses = append(out.Uses, PlaybookUse{ID: t.ID, Name: t.Name, RepoURL: t.RepoURL, Schedule: t.IsSchedule(), Version: t.Playbook.Version})
	}
	return out, nil
}

//go:embed examples/*.md examples/*.json
var exampleFiles embed.FS

// Examples são os playbooks prontos. Nenhum existe até alguém o salvar num perfil.
func Examples() ([]cp.Playbook, error) {
	entries, err := exampleFiles.ReadDir("examples")
	if err != nil {
		return nil, err
	}
	out := []cp.Playbook{}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		data, err := exampleFiles.ReadFile("examples/" + e.Name())
		if err != nil {
			return nil, err
		}
		text, err := exampleFiles.ReadFile("examples/" + name + ".md")
		if err != nil {
			return nil, err
		}
		var p cp.Playbook
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, err
		}
		p.Text = string(text)
		if p, err = p.Clean(); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		out = append(out, p)
	}
	return out, nil
}
