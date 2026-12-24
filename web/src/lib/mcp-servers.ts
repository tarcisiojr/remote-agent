import type { Agent, McpBlocked, McpLogin, McpReason, McpServer, McpServerChange } from "./api"

/** O servidor como um pedido que não troca nenhum cabeçalho. */
export function mcpRequest(s: McpServer): McpServerChange {
  const { name, description, url, auth, scopes, clientId, tools, enabled, unattended, version } = s
  const headers = s.headers.map((h) => ({ name: h }))
  return { name, description, url, auth, scopes, clientId, tools, enabled, unattended, version, headers }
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
  secret: "A credencial não está guardada. Edite o servidor e informe-a de novo.",
  logins:
    "As regras não aceitam servidores com o login de cada pessoa. As conexões que já existem estão paradas, e cada pessoa ainda pode desfazer a sua.",
  issuer:
    "Falta aprovar o endereço de login. Quem cuida do servidor o confere em Testar; só depois as pessoas se conectam.",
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
  scope: "A sua conta não tem a permissão que o servidor exige. Conecte de novo para pedi-la.",
  login_unreachable:
    "O endereço de login não respondeu, ou leva a uma rede interna que a instalação não liberou para servidores MCP.",
  login_none:
    "O servidor não diz onde se faz o login. Se ele aceita uma credencial fixa, edite-o e escolha os cabeçalhos.",
  login_resource:
    "O servidor diz ser outro endereço, e o login não foi aceito. Confira se o endereço cadastrado é o que a documentação dele traz.",
  login_metadata: "O servidor de login respondeu com dados incompletos ou que não batem com o endereço dele.",
  login_pkce: "O servidor de login não oferece PKCE com S256, uma proteção que a plataforma exige.",
  login_origin:
    "A página de login fica em outro endereço, e o servidor de login não garante de quem é a resposta. Sem isso, um servidor mal-intencionado poderia ficar com o acesso de outro.",
  login_client:
    "O servidor de login não cadastra a plataforma sozinho. Cadastre-a lá, com o endereço de retorno que aparece ao editar o servidor, e informe o client aqui.",
  login_changed:
    "O servidor passou a indicar outro endereço de login. Ninguém se conecta até quem cuida dele conferir e aprovar o novo.",
}

/** Por que o teste não deu certo. */
export const mcpReason = (reason: McpReason): string => REASONS[reason]

/** Por que a pessoa precisa autorizar de novo. */
export function mcpLoginStopped({ state, reason }: McpLogin): string {
  if (state === "expired") return "O acesso venceu, e o servidor de login não deu como renová-lo."
  if (reason === "client") return "O cadastro da plataforma no servidor de login mudou."
  if (reason === "unsaved") return "O cofre não guardou a última autorização."
  return "O servidor de login recusou a renovação."
}

/** O endereço de um servidor de login, como a pessoa o vê na barra do navegador. */
export const issuerHost = (issuer: string): string => (URL.canParse(issuer) ? new URL(issuer).host : issuer)
