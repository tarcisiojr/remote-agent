// Package profiles guarda as instruções e as skills da organização, dos times e
// das pessoas, e monta o que cada sandbox recebe delas.
package profiles

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// maxInstructions limita as instruções de um perfil: elas entram inteiras no
// contexto de toda sessão.
const maxInstructions = 16000

// Store é o que o serviço guarda e consulta.
type Store interface {
	cp.ProfileStore
	cp.PlaybookStore
	GetTeam(ctx context.Context, id string) (cp.Team, error)
}

// Sandboxes é o que os perfis usam do ciclo de vida das sandboxes.
type Sandboxes interface {
	cp.Auditor
	Get(ctx context.Context, user cp.User, action cp.Action, id string) (cp.Sandbox, error)
	StartingSandbox(ctx context.Context, id string) (cp.Sandbox, cp.User, error)
	PolicyFor(ctx context.Context, teamID string) (cp.Policy, error)
	AgentContext(bp cp.Blueprint, res cp.Resources, allowed cp.SandboxPolicy) string
	OrgContext() string
	SavedValueIn(ctx context.Context, userID, text string) (string, error)
}

// Applier pede a uma sandbox ligada que aplique o perfil de agora (o Relay).
type Applier interface {
	ApplyProfile(ctx context.Context, sandboxID string) error
}

// Servers diz que servidores MCP uma sandbox recebe agora.
type Servers interface {
	ForSandbox(ctx context.Context, sb cp.Sandbox, owner cp.User) ([]cp.MCPServer, error)
	// Unreachable são os ids dos que a rede de uma sandbox nova não alcança.
	Unreachable(ctx context.Context, of cp.NetworkTarget, servers []cp.MCPServer) ([]string, error)
}

// Service cuida dos perfis e do que cada sandbox recebe.
type Service struct {
	store      Store
	sandboxes  Sandboxes
	blueprints cp.BlueprintSource
	applier    Applier
	log        *slog.Logger
	now        func() time.Time
	// MCP são os servidores que uma sandbox recebe junto com o perfil; nil, nenhum.
	MCP Servers
	// deliveries guarda a leitura e a gravação do que cada sandbox buscou e
	// aplicou. Há um control plane só.
	deliveries sync.Mutex
}

// New cria o serviço. Sem applier, o perfil só chega na partida.
func New(store Store, sandboxes Sandboxes, blueprints cp.BlueprintSource, applier Applier, log *slog.Logger) *Service {
	return &Service{store: store, sandboxes: sandboxes, blueprints: blueprints, applier: applier, log: log, now: time.Now}
}

// Mine é como a API chama o perfil de quem pede.
const Mine = "me"

// RefOf traduz o nível de um endereço: "me", "organization" ou o id de um time.
func RefOf(user cp.User, level string) cp.ProfileRef {
	switch level {
	case Mine:
		return cp.ProfileRef{Level: cp.ProfilePerson, OwnerID: user.ID}
	case string(cp.ProfileOrg):
		return cp.ProfileRef{Level: cp.ProfileOrg}
	}
	return cp.ProfileRef{Level: cp.ProfileTeam, TeamID: level}
}

func authorize(user cp.User, ref cp.ProfileRef, access cp.ProfileAccess) error {
	return cp.Authorize(user, ref.Action(access), ref.Resource())
}

// Profile é um perfil como quem o abre vê.
type Profile struct {
	Level        cp.ProfileLevel  `json:"level"`
	TeamID       string           `json:"teamId,omitempty"`
	CanEdit      bool             `json:"canEdit"`
	Instructions *cp.ProfileItem  `json:"instructions"`
	Skills       []cp.ProfileItem `json:"skills"`
	Playbooks    []cp.ProfileItem `json:"playbooks"`
	// Dismissed são os ids das skills deste perfil que quem pediu dispensou.
	Dismissed []string `json:"dismissed"`
	// Policy são as regras que valem aqui, já com a escolha do time.
	Policy cp.ProfilePolicy `json:"policy"`
	// Size é quanto o perfil ocupa nas sandboxes, em bytes. Os playbooks não vão a elas.
	Size int `json:"size"`
}

// Get devolve o perfil, sem o conteúdo das skills e dos playbooks.
func (s *Service) Get(ctx context.Context, user cp.User, ref cp.ProfileRef) (Profile, error) {
	if err := authorize(user, ref, cp.ReadProfile); err != nil {
		return Profile{}, err
	}
	policy, err := s.effectivePolicy(ctx, ref.TeamID)
	if err != nil {
		return Profile{}, err
	}
	items, err := s.store.ListProfileItems(ctx, []cp.ProfileRef{ref}, true)
	if err != nil {
		return Profile{}, err
	}
	dismissed, err := s.store.DismissedProfileItems(ctx, user.ID)
	if err != nil {
		return Profile{}, err
	}
	out := Profile{
		Level: ref.Level, TeamID: ref.TeamID, CanEdit: authorize(user, ref, cp.WriteProfile) == nil,
		Skills: []cp.ProfileItem{}, Playbooks: []cp.ProfileItem{}, Dismissed: []string{}, Policy: policy,
	}
	for _, i := range items {
		if i.Kind == cp.ProfilePlaybook {
			i.Files = nil
			out.Playbooks = append(out.Playbooks, i)
			continue
		}
		out.Size += i.Size
		if i.Kind == cp.ProfileInstructions {
			out.Instructions = &i
			continue
		}
		i.Files = nil
		out.Skills = append(out.Skills, i)
		if slices.Contains(dismissed, i.ID) {
			out.Dismissed = append(out.Dismissed, i.ID)
		}
	}
	return out, nil
}

// item devolve o item, na versão pedida, se a pessoa puder.
func (s *Service) item(ctx context.Context, user cp.User, access cp.ProfileAccess, id string, version int) (cp.ProfileItem, error) {
	i, err := s.store.GetProfileItem(ctx, id, version)
	if err == nil {
		err = authorize(user, i.ProfileRef, access)
	}
	if err != nil {
		return cp.ProfileItem{}, err
	}
	return i, nil
}

// Item devolve as instruções ou uma skill com o conteúdo; version zero é a em
// vigor.
func (s *Service) Item(ctx context.Context, user cp.User, id string, version int) (cp.ProfileItem, error) {
	return s.item(ctx, user, cp.ReadProfile, id, version)
}

// Versions lista as versões guardadas do item.
func (s *Service) Versions(ctx context.Context, user cp.User, id string) ([]cp.ProfileVersion, error) {
	if _, err := s.item(ctx, user, cp.ReadProfile, id, 0); err != nil {
		return nil, err
	}
	return s.store.ProfileVersions(ctx, id)
}

// SaveInstructions grava as instruções do perfil; vazio as apaga. base é a
// versão que a pessoa estava editando, ou zero se não havia nenhuma.
func (s *Service) SaveInstructions(ctx context.Context, user cp.User, ref cp.ProfileRef, text string, base int) error {
	if err := authorize(user, ref, cp.WriteProfile); err != nil {
		return err
	}
	items, err := s.store.ListProfileItems(ctx, []cp.ProfileRef{ref}, false)
	if err != nil {
		return err
	}
	item := cp.ProfileItem{ProfileRef: ref, Kind: cp.ProfileInstructions, Enabled: true}
	if i := slices.IndexFunc(items, func(i cp.ProfileItem) bool { return i.Kind == cp.ProfileInstructions }); i >= 0 {
		item = items[i]
	}
	if item.Version != base {
		return cp.ErrProfileStale
	}
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		if base == 0 {
			return nil
		}
		return s.delete(ctx, user, item)
	}
	if utf8.RuneCountInString(text) > maxInstructions {
		return invalid("as instruções aceitam até %d caracteres; leve o detalhe para uma skill, que o agente só lê quando precisa", maxInstructions)
	}
	policy, err := s.effectivePolicy(ctx, ref.TeamID)
	if err != nil {
		return err
	}
	if err := checkText("o texto", text, policy.MaxFileKB); err != nil {
		return err
	}
	item.Files, item.Size = map[string]string{cp.InstructionsFile: text}, len(text)
	_, err = s.put(ctx, user, item, policy, "")
	return err
}

// SkillRequest são os arquivos de uma skill, por caminho.
type SkillRequest struct {
	Files map[string]string `json:"files"`
	// Version é a que a pessoa estava editando; não se usa ao criar.
	Version int `json:"version"`
}

// CreateSkill põe uma skill nova no perfil. Ela nasce ligada.
func (s *Service) CreateSkill(ctx context.Context, user cp.User, ref cp.ProfileRef, req SkillRequest) (cp.ProfileItem, error) {
	if err := authorize(user, ref, cp.WriteProfile); err != nil {
		return cp.ProfileItem{}, err
	}
	return s.saveSkill(ctx, user, cp.ProfileItem{ProfileRef: ref, Kind: cp.ProfileSkill, Enabled: true}, req.Files, "")
}

// UpdateSkill grava uma versão nova da skill.
func (s *Service) UpdateSkill(ctx context.Context, user cp.User, id string, req SkillRequest) (cp.ProfileItem, error) {
	i, err := s.item(ctx, user, cp.WriteProfile, id, 0)
	if err != nil {
		return cp.ProfileItem{}, err
	}
	if i.Kind != cp.ProfileSkill {
		return cp.ProfileItem{}, cp.ErrNotFound
	}
	if i.Version != req.Version {
		return cp.ProfileItem{}, cp.ErrProfileStale
	}
	return s.saveSkill(ctx, user, i, req.Files, "")
}

func (s *Service) saveSkill(ctx context.Context, user cp.User, item cp.ProfileItem, files map[string]string, action string) (cp.ProfileItem, error) {
	policy, err := s.effectivePolicy(ctx, item.TeamID)
	if err != nil {
		return cp.ProfileItem{}, err
	}
	if item.Level == cp.ProfilePerson && !policy.PersonalSkills {
		return cp.ProfileItem{}, invalid("a organização não aceita skills pessoais")
	}
	files = maps.Clone(files)
	parsed, err := checkSkill(files, policy)
	if err != nil {
		return cp.ProfileItem{}, err
	}
	item.Name, item.Description, item.Commands = parsed.name, parsed.description, parsed.commands
	item.Files, item.Size = files, parsed.size
	return s.put(ctx, user, item, policy, action)
}

// put grava a versão seguinte do item e a registra na auditoria.
func (s *Service) put(ctx context.Context, user cp.User, item cp.ProfileItem, policy cp.ProfilePolicy, action string) (cp.ProfileItem, error) {
	if err := s.refuseSavedValues(ctx, user, item.Files); err != nil {
		return cp.ProfileItem{}, err
	}
	hash := protocol.HashFiles(item.Files)
	if item.Version > 0 && hash == item.Hash {
		return s.Item(ctx, user, item.ID, 0) // nada mudou: não vira versão
	}
	if action == "" {
		action = "update"
	}
	item.Hash, item.AuthorID = hash, user.ID
	if item.Version++; item.Version == 1 {
		item.ID, action = ids.New("prf-"), "create"
	}
	err := s.store.SaveProfileItem(ctx, item, policy)
	switch {
	case errors.Is(err, cp.ErrProfileStale):
		return cp.ProfileItem{}, err
	case errors.Is(err, cp.ErrConflict) && item.Kind == cp.ProfileInstructions:
		return cp.ProfileItem{}, cp.ErrProfileStale // outra aba as criou primeiro
	case errors.Is(err, cp.ErrConflict):
		return cp.ProfileItem{}, fmt.Errorf("%w: este perfil já tem %s", cp.ErrConflict, map[string]string{cp.ProfileSkill: "uma skill chamada ", cp.ProfilePlaybook: "um playbook chamado "}[item.Kind]+item.Name)
	case errors.Is(err, cp.ErrProfileFull) && item.Kind == cp.ProfilePlaybook:
		return cp.ProfileItem{}, invalid("o perfil já tem %d playbooks, que é o limite; apague o que não se usa", policy.MaxPlaybooks)
	case errors.Is(err, cp.ErrProfileFull):
		return cp.ProfileItem{}, fmt.Errorf("%w (%d KB e %d skills); apague o que não se usa", err, policy.MaxLevelKB, policy.MaxSkills)
	case err != nil:
		return cp.ProfileItem{}, err
	}
	s.audit(ctx, user, action, item, "")
	return s.Item(ctx, user, item.ID, 0)
}

// refuseSavedValues impede que o valor de uma variável de quem salva, ou de um time dela,
// vá para um perfil.
func (s *Service) refuseSavedValues(ctx context.Context, user cp.User, files map[string]string) error {
	name, err := s.sandboxes.SavedValueIn(ctx, user.ID, strings.Join(slices.Collect(maps.Values(files)), "\n"))
	if err == nil && name != "" {
		err = invalid("o conteúdo tem o valor da variável %s; cite só o nome dela", name)
	}
	return err
}

// audit registra a mudança com o hash, nunca com o conteúdo. As pessoais têm
// ações próprias, cujo detalhe só a pessoa lê.
func (s *Service) audit(ctx context.Context, user cp.User, action string, item cp.ProfileItem, extra string) {
	prefix, detail := "profile.", string(item.Level)
	switch item.Level {
	case cp.ProfilePerson:
		prefix = "profile.personal_"
	case cp.ProfileTeam:
		detail += "=" + item.TeamID
	}
	detail += ", " + labelOf(item)
	detail += fmt.Sprintf(", versão %d, sha256=%s%s", item.Version, item.Hash, extra)
	s.sandboxes.Audit(ctx, user, prefix+action, item.ID, detail)
}

// labelOf é como o item aparece numa frase.
func labelOf(item cp.ProfileItem) string {
	switch item.Kind {
	case cp.ProfileSkill:
		return "skill " + item.Name
	case cp.ProfilePlaybook:
		return "playbook " + item.Name
	}
	return "instruções"
}

// Restore volta a uma versão guardada, que vira a mais nova. Ela passa pelas
// regras de agora.
func (s *Service) Restore(ctx context.Context, user cp.User, id string, version int) (cp.ProfileItem, error) {
	now, err := s.item(ctx, user, cp.WriteProfile, id, 0)
	if err != nil {
		return cp.ProfileItem{}, err
	}
	old, err := s.store.GetProfileItem(ctx, id, version)
	if err != nil {
		return cp.ProfileItem{}, err
	}
	if now.Kind == cp.ProfileSkill {
		return s.saveSkill(ctx, user, now, old.Files, "restore")
	}
	if now.Kind == cp.ProfilePlaybook {
		p, err := cp.PlaybookOf(old)
		if err != nil {
			return cp.ProfileItem{}, err
		}
		return s.savePlaybook(ctx, user, now, p, "restore")
	}
	policy, err := s.effectivePolicy(ctx, now.TeamID)
	if err != nil {
		return cp.ProfileItem{}, err
	}
	now.Files, now.Size = old.Files, old.Size
	return s.put(ctx, user, now, policy, "restore")
}

// SetState liga ou desliga uma skill e diz se ela é obrigatória.
func (s *Service) SetState(ctx context.Context, user cp.User, id string, enabled, required bool) (cp.ProfileItem, error) {
	i, err := s.item(ctx, user, cp.WriteProfile, id, 0)
	if err != nil {
		return cp.ProfileItem{}, err
	}
	if i.Kind != cp.ProfileSkill {
		return cp.ProfileItem{}, cp.ErrNotFound
	}
	if required && i.Level == cp.ProfilePerson {
		return cp.ProfileItem{}, invalid("só uma skill do time ou da organização pode ser obrigatória")
	}
	if err := s.store.SetProfileItemState(ctx, id, enabled, required); err != nil {
		return cp.ProfileItem{}, err
	}
	s.audit(ctx, user, "state", i, fmt.Sprintf(", ligada=%t, obrigatória=%t", enabled, required))
	i.Enabled, i.Required = enabled, required
	return i, nil
}

// Delete apaga as instruções ou uma skill, com as versões guardadas.
func (s *Service) Delete(ctx context.Context, user cp.User, id string) error {
	i, err := s.item(ctx, user, cp.RemoveFromProfile, id, 0)
	if err != nil {
		return err
	}
	return s.delete(ctx, user, i)
}

func (s *Service) delete(ctx context.Context, user cp.User, item cp.ProfileItem) error {
	if err := s.store.DeleteProfileItem(ctx, item.ID); err != nil {
		return err
	}
	s.audit(ctx, user, "delete", item, "")
	return nil
}

// Dismiss dispensa, só para a pessoa, uma skill do time ou da organização.
func (s *Service) Dismiss(ctx context.Context, user cp.User, id string, dismissed bool) error {
	i, err := s.item(ctx, user, cp.ReadProfile, id, 0)
	if err != nil {
		return err
	}
	switch {
	case i.Kind != cp.ProfileSkill || i.Level == cp.ProfilePerson:
		return invalid("só se dispensa uma skill do time ou da organização")
	case dismissed && i.Required:
		return fmt.Errorf("%w: esta skill é obrigatória", cp.ErrConflict)
	}
	return s.store.DismissProfileItem(ctx, user.ID, id, dismissed)
}

// Import lê uma skill de um .zip ou .tar.gz e devolve os arquivos, sem gravar
// nada: a pessoa os revê e salva como faria com uma escrita à mão.
func (s *Service) Import(ctx context.Context, user cp.User, ref cp.ProfileRef, data []byte) (map[string]string, error) {
	if err := authorize(user, ref, cp.WriteProfile); err != nil {
		return nil, err
	}
	policy, err := s.effectivePolicy(ctx, ref.TeamID)
	if err != nil {
		return nil, err
	}
	files, err := unpack(data, policy)
	if err != nil {
		return nil, err
	}
	if _, err := checkSkill(files, policy); err != nil {
		return nil, err
	}
	return files, nil
}
