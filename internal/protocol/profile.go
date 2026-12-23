package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

const (
	// AgentProfilePath é onde o agentd busca (GET) o perfil da sandbox dele e
	// conta (POST) o que aplicou.
	AgentProfilePath = "/v1/agent/profile"
	// PlatformProfilePath é a rota interna do control plane que a atende.
	PlatformProfilePath = "/internal/profile"
	// MaxProfileSize limita a resposta com o perfil: três níveis no maior teto que
	// a organização aceita, com folga para os escapes do JSON.
	MaxProfileSize = 32 << 20
)

// ProfileSkill é uma skill entregue à sandbox: o nome da pasta e os arquivos.
type ProfileSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Files é o conteúdo por caminho, relativo à pasta da skill.
	Files map[string]string `json:"files"`
}

// Profile é o que os perfis entregam a uma sandbox.
type Profile struct {
	Hash string `json:"hash"`
	// Instructions já diz de onde vem cada parte; vazio se ninguém escreveu.
	Instructions string         `json:"instructions"`
	Skills       []ProfileSkill `json:"skills"`
	// MCPServers fica fora do hash: o agentd das sandboxes de antes dele confere o hash sem
	// conhecer o campo, e recusaria o perfil inteiro.
	MCPServers []MCPServer `json:"mcpServers,omitempty"`
}

// ProfileResult é o que o agentd conta depois de aplicar um perfil.
type ProfileResult struct {
	Hash string `json:"hash"`
	// Error diz o que não foi aplicado; vazio, tudo foi.
	Error string `json:"error,omitempty"`
	// MCP diz que o agentd conhece os servidores MCP: o de antes deles aplica o resto e não conta
	// que os ignorou.
	MCP bool `json:"mcp,omitempty"`
}

// MaxProfileError limita o texto de ProfileResult.Error.
const MaxProfileError = 500

// Digest é o hash das instruções e das skills.
func (p Profile) Digest() string {
	p.Hash, p.MCPServers = "", nil
	return digest(p)
}

// HashFiles identifica o conteúdo de uma skill, sem depender da ordem.
func HashFiles(files map[string]string) string { return digest(files) }

// HashJSON identifica um valor pelo JSON dele.
func HashJSON(v any) string { return digest(v) }

// digest usa o JSON, que ordena as chaves dos mapas. Só há textos: não falha.
func digest(v any) string {
	data, _ := json.Marshal(v)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

var (
	skillName    = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	skillSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
)

// Limites do formato Agent Skills e dos caminhos dentro de uma skill.
const (
	MaxSkillName  = 64
	maxSkillPath  = 200
	maxSkillDepth = 6
)

// ValidSkillName confere o nome no formato aberto Agent Skills.
func ValidSkillName(name string) bool {
	return len(name) <= MaxSkillName && skillName.MatchString(name)
}

// ValidSkillPath aceita só caminhos relativos de nomes simples: sem "..", sem
// começar com ponto e sem nada que dois sistemas leiam de formas diferentes.
func ValidSkillPath(path string) bool {
	segments := strings.Split(path, "/")
	if len(path) > maxSkillPath || len(segments) > maxSkillDepth {
		return false
	}
	for _, s := range segments {
		if !skillSegment.MatchString(s) || strings.HasSuffix(s, ".") {
			return false
		}
	}
	return true
}

// Check confere o que chegou: o hash e cada nome que vira arquivo.
func (p Profile) Check() error {
	if p.Digest() != p.Hash {
		return fmt.Errorf("%w: o perfil não confere com o hash", ErrInvalidMessage)
	}
	for _, s := range p.Skills {
		if !ValidSkillName(s.Name) {
			return fmt.Errorf("%w: nome de skill %q", ErrInvalidMessage, s.Name)
		}
		for path := range s.Files {
			if !ValidSkillPath(path) {
				return fmt.Errorf("%w: caminho %q na skill %s", ErrInvalidMessage, path, s.Name)
			}
		}
	}
	return checkMCPServers(p.MCPServers)
}

// InsertProfile põe as instruções dos perfis entre as da instalação (org) e as
// do blueprint, que vêm juntas em context. Sem perfil, context volta igual.
func InsertProfile(context, org, profile string) string {
	if strings.TrimSpace(profile) == "" {
		return context
	}
	org = strings.TrimSpace(org)
	rest, ok := strings.CutPrefix(context, org)
	if !ok {
		org, rest = "", context
	}
	parts := []string{}
	for _, part := range []string{org, strings.TrimSpace(profile)} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	if rest = strings.TrimSpace(rest); rest != "" {
		parts = append(parts, "## Instruções do blueprint e desta sandbox", rest)
	}
	return strings.Join(parts, "\n\n")
}
