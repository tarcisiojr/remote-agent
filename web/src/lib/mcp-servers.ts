import type { Agent, McpBlocked, McpReason, McpServer, McpServerChange } from "./api"

/** O servidor como um pedido que não troca nenhum cabeçalho. */
export function mcpRequest(s: McpServer): McpServerChange {
  const { name, description, url, tools, enabled, unattended, version } = s
  const headers = s.headers.map((h) => ({ name: h }))
  return { name, description, url, tools, enabled, unattended, version, headers }
}

/** Se os dois endereços são do mesmo servidor: a credencial guardada só vale ali. */
export function sameServer(a: string, b: string): boolean {
  const [x, y] = [a, b].map((url) => (URL.canParse(url) ? new URL(url).origin : ""))
  return x !== "" && x === y
}

/** Os agentes homologados que não recebem os servidores do cadastro. */
export function withoutMcp(agents: Agent[]): string[] {
  return agents.filter((a) => a.enabled && !a.loginOf && !a.mcpServers).map((a) => a.name)
}

const BLOCKED: Record<McpBlocked, string> = {
  policy: "As regras não aceitam servidores pessoais.",
  network: "O destino não está liberado na rede. Quem administra a plataforma o libera em Configurações → Rede.",
  secret: "A credencial não está guardada. Edite o servidor e informe os cabeçalhos de novo.",
  name: "A organização tem um servidor ligado com este nome, e é ele que chega. Mude o nome deste para usar os dois.",
  team: "Um time seu tem um servidor ligado com este nome: nas sandboxes dele, vale o do time. Mude o nome deste para usar os dois.",
}

/** Por que um servidor não chega aos agentes. */
export const mcpBlocked = (reason: McpBlocked): string => BLOCKED[reason]

const REASONS: Record<McpReason, string> = {
  network: BLOCKED.network,
  address:
    "O endereço não existe, ou leva a uma rede interna que a instalação não liberou para servidores MCP. Confira o nome.",
  no_answer: "O servidor não respondeu a tempo. Confira se ele está no ar e se o endereço está certo.",
  tls: "O certificado do servidor não é aceito.",
  denied: "O servidor recusou a credencial. Confira o nome e o valor dos cabeçalhos, e se o token ainda vale.",
  rejected:
    "O servidor recusou o pedido, ou mandou para outro endereço. Confira o caminho, que costuma acabar em /mcp.",
  protocol: "Algo respondeu, mas não como um servidor MCP por HTTP. Confira o caminho, que costuma acabar em /mcp.",
  too_big: "A resposta passa do tamanho que a organização aceita.",
}

/** Por que o teste não deu certo. */
export const mcpReason = (reason: McpReason): string => REASONS[reason]
