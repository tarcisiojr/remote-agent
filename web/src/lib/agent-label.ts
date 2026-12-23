import type { Agent } from "@/lib/api"

/** O nome do agente nas escolhas, com o aviso de que as regras o impedem. */
export const agentLabel = (agent: Agent) => (agent.blocked ? `${agent.name} (impedido)` : agent.name)
