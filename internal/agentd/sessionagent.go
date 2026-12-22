package agentd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"remote-agents/internal/protocol"
	"remote-agents/internal/shell"
)

// Dois agentes podem ter o mesmo executável e a mesma variável de estado (um de
// produção e a cópia de homologação): só o agente da sessão diz qual instalação
// roda e em que pasta fica o login.

// agentLine troca o executável da linha pelo da instalação do agente, quando
// ele tem uma. Sem ela, quem decide é o PATH (ver agentPath).
func agentLine(line string, agent *protocol.SessionAgent) string {
	if agent == nil || !agent.Installed {
		return line
	}
	line = strings.TrimSpace(line)
	binary := strings.Fields(line)[0]
	return filepath.Join(agentsDir, agent.ID, "bin", binary) + line[len(binary):]
}

// agentEnviron são as variáveis que mudam conforme o agente da sessão.
func agentEnviron(agent *protocol.SessionAgent) []string {
	if agent == nil || agent.StateEnv == "" {
		return nil
	}
	return []string{agent.StateEnv + "=" + agent.StateDir}
}

// withAgentPath faz o que o agente chama pelo nome vir da instalação dele. Vai na
// linha, e não com as variáveis, porque o tmux ignora um PATH passado com -e.
func withAgentPath(line string, agent *protocol.SessionAgent) string {
	if agent == nil {
		return line
	}
	return "PATH=" + shell.Quote(agentPath(os.Getenv("PATH"), agent)) + "; " + line
}

// agentPath põe a pasta do agente, e depois a da base dele, na frente das dos
// outros agentes. As ferramentas do projeto continuam antes de todas.
func agentPath(path string, agent *protocol.SessionAgent) string {
	own, base := filepath.Join(agentsDir, agent.ID, "bin"), filepath.Join(agentsDir, agent.Base, "bin")
	rank := func(dir string) int {
		switch {
		case !strings.HasPrefix(dir, agentsDir+string(filepath.Separator)):
			return 0
		case dir == own:
			return 1
		case dir == base:
			return 2
		default:
			return 3
		}
	}
	dirs := filepath.SplitList(path)
	slices.SortStableFunc(dirs, func(a, b string) int { return rank(a) - rank(b) })
	return strings.Join(dirs, string(os.PathListSeparator))
}

// ParseAgents lê os agentes cadastrados desta sandbox (AGENTD_AGENTS). Um valor
// ilegível vale como nenhum: as sessões voltam com o agente da plataforma.
func ParseAgents(raw string) []protocol.SessionAgent {
	var agents []protocol.SessionAgent
	if json.Unmarshal([]byte(raw), &agents) != nil {
		return nil
	}
	return slices.DeleteFunc(agents, func(a protocol.SessionAgent) bool { return a.Validate() != nil })
}
