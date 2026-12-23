package profiles

import (
	"fmt"
	"slices"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/protocol"
)

// State diz se uma skill chega ao agente e, se não, por quê.
type State string

// Estados de uma skill numa composição.
const (
	Active    State = "active"
	Disabled  State = "disabled"  // desligada por quem cuida do perfil
	Dismissed State = "dismissed" // dispensada pela pessoa
	Blocked   State = "blocked"   // as regras da organização ou do time não a aceitam
	Hidden    State = "hidden"    // outra com o mesmo nome, de um nível acima, vale no lugar
)

// Skill é uma skill com o que acontece com ela numa sandbox.
type Skill struct {
	cp.ProfileItem
	State State `json:"state"`
	// HiddenBy é o id da que vale no lugar desta.
	HiddenBy string `json:"hiddenBy,omitempty"`
}

// Composition é o que os perfis entregam a uma sandbox, com o motivo de cada
// parte que ficou de fora.
type Composition struct {
	// Instructions são as partes escritas, na ordem em que valem.
	Instructions []cp.ProfileItem `json:"instructions"`
	Skills       []Skill          `json:"skills"`
	// MCPServers são os que a sandbox recebe.
	MCPServers []Server `json:"mcpServers"`
	names      labels
}

// Server é um servidor MCP entregue junto com o perfil.
type Server struct {
	ID          string          `json:"id"`
	Level       cp.ProfileLevel `json:"level"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	// Blocked, só na prévia, diz por que ele não responderia: "network".
	Blocked string `json:"blocked,omitempty"`
}

// labels diz ao agente de quem é cada nível.
type labels struct{ team, person string }

func (l labels) of(level cp.ProfileLevel) string {
	switch level {
	case cp.ProfileOrg:
		return "da organização"
	case cp.ProfileTeam:
		return "do time " + l.team
	}
	return "pessoal de " + l.person
}

var levelOrder = []cp.ProfileLevel{cp.ProfileOrg, cp.ProfileTeam, cp.ProfilePerson}

// compose resolve o que vale. Entre skills de mesmo nome fica a do nível de
// cima; a que não chega ao agente não esconde ninguém.
func compose(items []cp.ProfileItem, dismissed []string, policy cp.ProfilePolicy, names labels) Composition {
	out := Composition{Instructions: []cp.ProfileItem{}, Skills: []Skill{}, MCPServers: []Server{}, names: names}
	items = slices.Clone(items)
	slices.SortStableFunc(items, func(a, b cp.ProfileItem) int {
		return slices.Index(levelOrder, a.Level) - slices.Index(levelOrder, b.Level)
	})
	winner := map[string]string{}
	for _, i := range items {
		if i.Kind == cp.ProfilePlaybook { // é um pedido: só vale quando alguém o escolhe
			continue
		}
		if i.Kind == cp.ProfileInstructions {
			out.Instructions = append(out.Instructions, i)
			continue
		}
		s := Skill{ProfileItem: i, State: Active}
		personal := i.Level == cp.ProfilePerson
		switch {
		case !i.Enabled:
			s.State = Disabled
		case i.Commands && !policy.Commands, personal && !policy.PersonalSkills:
			s.State = Blocked
		case !personal && !i.Required && slices.Contains(dismissed, i.ID):
			s.State = Dismissed
		case winner[i.Name] != "":
			s.State, s.HiddenBy = Hidden, winner[i.Name]
		default:
			winner[i.Name] = i.ID
		}
		out.Skills = append(out.Skills, s)
	}
	return out
}

func (c Composition) active() []Skill {
	return slices.DeleteFunc(slices.Clone(c.Skills), func(s Skill) bool { return s.State != Active })
}

// layers registra o que foi entregue, com a versão e o hash de cada parte.
func (c Composition) layers() []cp.ProfileLayer {
	out := []cp.ProfileLayer{}
	add := func(i cp.ProfileItem) {
		out = append(out, cp.ProfileLayer{Level: i.Level, Kind: i.Kind, ItemID: i.ID, Name: i.Name, Version: i.Version, Hash: i.Hash})
	}
	for _, i := range c.Instructions {
		add(i)
	}
	for _, s := range c.active() {
		add(s.ProfileItem)
	}
	for _, s := range c.MCPServers {
		// O resto do cadastro a plataforma confere a cada pedido: não muda nada na sandbox.
		out = append(out, cp.ProfileLayer{Level: s.Level, Kind: cp.ProfileMCP, ItemID: s.ID, Name: s.Name})
	}
	return out
}

const profileIntro = `## Perfis

As partes abaixo foram escritas por pessoas da organização, na ordem em que valem: organização, time e pessoa. Se duas se contradisserem, siga a que vem antes.`

// Text são as instruções dos perfis, dizendo de onde vem cada parte. Sem nada a
// entregar, é vazio.
func (c Composition) Text() string {
	parts := []string{}
	for _, i := range c.Instructions {
		parts = append(parts, "### Perfil "+c.names.of(i.Level), strings.TrimSpace(i.Files[cp.InstructionsFile]))
	}
	if skills := c.skillsText(); skills != "" {
		parts = append(parts, "### Skills dos perfis", skills)
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(append([]string{profileIntro}, parts...), "\n\n")
}

func (c Composition) skillsText() string {
	lines := []string{}
	for _, level := range levelOrder {
		names := []string{}
		for _, s := range c.active() {
			if s.Level == level {
				names = append(names, s.Name)
			}
		}
		if len(names) > 0 {
			lines = append(lines, fmt.Sprintf("- Perfil %s: %s", c.names.of(level), strings.Join(names, ", ")))
		}
	}
	return strings.Join(lines, "\n")
}

// bundle é o pacote que vai para a sandbox.
func (c Composition) bundle() protocol.Profile {
	out := protocol.Profile{Instructions: c.Text(), Skills: []protocol.ProfileSkill{}}
	for _, s := range c.active() {
		out.Skills = append(out.Skills, protocol.ProfileSkill{Name: s.Name, Description: s.Description, Files: s.Files})
	}
	for _, s := range c.MCPServers {
		out.MCPServers = append(out.MCPServers, protocol.MCPServer{ID: s.ID, Name: s.Name})
	}
	out.Hash = out.Digest()
	return out
}
