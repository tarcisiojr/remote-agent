import { useQuery } from "@tanstack/react-query"
import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type McpLogin, type McpLoginFound, type McpServer } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { McpServersBlock } from "./mcp-servers-block"

const { api, toast, leaveTo } = vi.hoisted(() => ({
  api: {
    listMcpServers: vi.fn(),
    listAgents: vi.fn(),
    createMcpServer: vi.fn(),
    updateMcpServer: vi.fn(),
    deleteMcpServer: vi.fn(),
    testMcpServer: vi.fn(),
    approveMcpIssuer: vi.fn(),
    connectMcp: vi.fn(),
    setMcpLoginTasks: vi.fn(),
    disconnectMcp: vi.fn(),
  },
  leaveTo: vi.fn(),
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
}))
vi.mock("@/lib/leave-to", () => ({ leaveTo }))
vi.mock("@/lib/api", async (original) => ({ ...(await original<typeof import("@/lib/api")>()), api }))
vi.mock("sonner", () => ({ toast }))

const server = (p: Partial<McpServer> = {}): McpServer => ({
  id: "m1",
  level: "team",
  name: "docs",
  description: "Busca na documentação",
  url: "https://mcp.example.com/mcp",
  auth: "headers",
  headers: ["Authorization"],
  scopes: [],
  tools: [],
  enabled: true,
  unattended: false,
  ready: true,
  hasSecret: false,
  changed: [],
  version: 4,
  savedBy: "Ana",
  createdAt: "2026-12-20T12:00:00Z",
  updatedAt: "2026-12-20T12:00:00Z",
  ...p,
})
const list = (items: McpServer[], p = {}) =>
  api.listMcpServers.mockResolvedValue({
    items,
    canEdit: true,
    canDelete: true,
    limit: 10,
    allowed: true,
    logins: true,
    ...p,
  })
const open = async () => userEvent.click(await screen.findByRole("button", { name: /^docs/ }))
const button = (name: string) => screen.getByRole("button", { name })
const field = (name: string) => screen.getByLabelText(name) as HTMLInputElement

beforeEach(() => {
  vi.resetAllMocks()
  api.listAgents.mockResolvedValue([])
  list([server()])
})

/** A prévia da página, que recarrega junto com a lista e demora mais. */
function SlowPreview() {
  useQuery({ queryKey: ["profiles", "preview"], queryFn: () => new Promise((done) => setTimeout(done, 80, "prévia")) })
  return null
}

it("cadastra com a credencial num campo escondido e abre o servidor novo", async () => {
  list([])
  renderWithQuery(
    <>
      <McpServersBlock level="team-web" />
      <SlowPreview />
    </>
  )
  expect(await screen.findByText("Nenhum servidor neste perfil.")).toBeTruthy()
  await userEvent.click(button("Novo servidor"))
  await userEvent.type(field("Nome"), "docs")
  await userEvent.type(field("Descrição"), "Busca na documentação")
  await userEvent.type(field("Endereço"), "https://mcp.example.com/mcp")
  expect(field("Nome do cabeçalho 1").value).toBe("Authorization")
  expect(field("Valor do cabeçalho 1").type).toBe("password")
  await userEvent.type(field("Valor do cabeçalho 1"), "Bearer abc")
  await userEvent.click(button("Outro cabeçalho"))
  await userEvent.click(button("Tirar o cabeçalho 2"))
  await userEvent.type(field("Só estas ferramentas (opcional)"), "buscar{enter}ler, listar")
  api.createMcpServer.mockResolvedValue(server())
  list([server()])
  await userEvent.click(button("Cadastrar servidor"))
  await waitFor(() =>
    expect(api.createMcpServer).toHaveBeenCalledWith("team-web", {
      name: "docs",
      description: "Busca na documentação",
      url: "https://mcp.example.com/mcp",
      auth: "headers",
      headers: [{ name: "Authorization", value: "Bearer abc" }],
      scopes: [],
      tools: ["buscar", "ler", "listar"],
      enabled: true,
      // Uma tarefa sem ninguém por perto só o recebe se alguém escolher.
      unattended: false,
    })
  )
  expect(await screen.findByRole("button", { name: "Testar" })).toBeTruthy()
  expect(document.activeElement).toBe(button("Novo servidor"))
})

it("testa, mostra o que mudou e leva os nomes para a lista de permitidas", async () => {
  list([server({ changed: ["ler"] })])
  api.testMcpServer.mockResolvedValue({
    tools: [
      { name: "buscar", description: "Procura <b>x</b>", allowed: true, changed: false },
      { name: "ler", description: "", allowed: false, changed: true },
    ],
  })
  renderWithQuery(<McpServersBlock level="team-web" />)
  expect(await screen.findByText("1 ferramenta mudou")).toBeTruthy()
  await open()
  expect(screen.getByText(/Teste de novo e leia as descrições/)).toBeTruthy()
  await userEvent.click(button("Testar"))
  const tools = within(await screen.findByRole("list", { name: "Ferramentas do servidor" }))
  // O texto é do servidor: aparece como texto.
  expect(tools.getByText("Procura <b>x</b>")).toBeTruthy()
  expect(tools.getByText("nova ou mudou")).toBeTruthy()
  expect(tools.getByText("não liberada")).toBeTruthy()
  await userEvent.click(button("Editar"))
  await userEvent.click(button("Preencher com as do teste"))
  expect(field("Só estas ferramentas (opcional)").value).toBe("buscar\nler")
  await userEvent.click(button("Cancelar"))
  expect(document.activeElement).toBe(button("Editar"))
})

it("diz por que o servidor não respondeu, ou que não tem ferramentas", async () => {
  api.testMcpServer.mockResolvedValueOnce({ tools: [], reason: "denied" }).mockResolvedValueOnce({ tools: [] })
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  await userEvent.click(button("Testar"))
  expect(await screen.findByText(/recusou a credencial/)).toBeTruthy()
  await userEvent.click(button("Testar"))
  expect(await screen.findByText(/não oferece nenhuma ferramenta/)).toBeTruthy()
  api.testMcpServer.mockRejectedValueOnce(new Error("cofre fora"))
  await userEvent.click(button("Testar"))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("mantém a credencial no mesmo servidor e a pede de novo em outro", async () => {
  api.updateMcpServer.mockRejectedValueOnce(new Error("nome repetido")).mockResolvedValue(server())
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  await userEvent.click(button("Editar"))
  expect(field("Valor do cabeçalho 1").required).toBe(false)
  await userEvent.clear(field("Endereço"))
  await userEvent.type(field("Endereço"), "https://outro.example.com/mcp")
  expect(field("Valor do cabeçalho 1").required).toBe(true)
  expect(screen.getByText(/informe todos os valores/)).toBeTruthy()
  await userEvent.clear(field("Endereço"))
  await userEvent.type(field("Endereço"), "https://mcp.example.com/v2")
  await userEvent.click(button("Salvar"))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  // A falha não perde o que a pessoa escreveu.
  expect(field("Endereço").value).toBe("https://mcp.example.com/v2")
  await userEvent.click(button("Salvar"))
  await waitFor(() => expect(screen.queryByRole("form")).toBeNull())
  expect(api.updateMcpServer).toHaveBeenLastCalledWith(
    "m1",
    expect.objectContaining({ headers: [{ name: "Authorization", value: "" }], url: "https://mcp.example.com/v2" })
  )
})

it("liga, libera para as tarefas e apaga", async () => {
  api.updateMcpServer.mockResolvedValue(server())
  api.deleteMcpServer.mockResolvedValue(undefined)
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  await userEvent.click(screen.getByRole("switch", { name: "Ligado" }))
  expect(api.updateMcpServer).toHaveBeenLastCalledWith("m1", expect.objectContaining({ enabled: false, version: 4 }))
  await waitFor(() => expect(screen.getByRole("switch", { name: "Ligado" })).not.toHaveProperty("ariaDisabled", "true"))
  await userEvent.click(screen.getByRole("switch", { name: "Usar sem ninguém por perto" }))
  await waitFor(() =>
    expect(api.updateMcpServer).toHaveBeenLastCalledWith("m1", expect.objectContaining({ unattended: true }))
  )
  await userEvent.click(button("Apagar o servidor docs"))
  await userEvent.click(await screen.findByRole("button", { name: "Apagar" }))
  await waitFor(() => expect(api.deleteMcpServer).toHaveBeenCalledWith("m1"))
})

it("quem só lê vê o servidor, sem mudar nada, e o agente que não o recebe", async () => {
  api.listAgents.mockResolvedValue([{ id: "codex", name: "Codex", enabled: true, mcpServers: false }])
  list(
    [
      server({ savedBy: undefined, tools: ["buscar"], headers: [], blocked: "network", changed: ["a", "b"] }),
      server({ id: "m2", name: "parado", enabled: false, blocked: "network" }),
    ],
    { canEdit: false, canDelete: false }
  )
  renderWithQuery(<McpServersBlock level="organization" />)
  expect(await screen.findByText(/Não chegam a Codex/)).toBeTruthy()
  await open()
  expect(screen.getByText("não chega aos agentes")).toBeTruthy()
  expect(screen.getByText("desligado")).toBeTruthy()
  expect(screen.getByText("2 ferramentas mudaram")).toBeTruthy()
  expect(screen.getByText(/não está liberado na rede/)).toBeTruthy()
  for (const name of ["Novo servidor", "Editar", "Testar", "Apagar o servidor docs"])
    expect(screen.queryByRole("button", { name })).toBeNull()
  expect(screen.queryByText("Salvo por")).toBeNull()
})

it("explica as regras fechadas, o limite e a falha ao carregar", async () => {
  list([server({ level: "person", blocked: "policy" })], { allowed: false })
  const view = renderWithQuery(<McpServersBlock level="me" />)
  expect(await screen.findByText(/desligou os servidores pessoais/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Novo servidor" })).toBeNull()
  view.unmount()
  list([server()], { limit: 1 })
  const full = renderWithQuery(<McpServersBlock level="team-web" />)
  expect(await screen.findByText(/chegou ao limite de 1/)).toBeTruthy()
  expect(button("Novo servidor")).toHaveProperty("disabled", true)
  full.unmount()
  api.listMcpServers.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<McpServersBlock level="team-web" />)
  expect(await screen.findByText(/Não foi possível carregar os servidores MCP/)).toBeTruthy()
})

it("não salva por cima do que outra pessoa mudou enquanto isso", async () => {
  api.updateMcpServer.mockRejectedValue(new ApiError(409, "conflict", "alguém mudou"))
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  await userEvent.click(button("Editar"))
  await userEvent.type(field("Descrição"), " interna")
  list([server({ version: 5, unattended: false, description: "Outra" })])
  await userEvent.click(button("Salvar"))
  expect(await screen.findByRole("alert")).toBeTruthy()
  expect(api.updateMcpServer).toHaveBeenCalledWith("m1", expect.objectContaining({ version: 4 }))
  // O que a pessoa escreveu continua ali para copiar.
  expect(field("Descrição").value).toBe("Busca na documentação interna")
  expect(button("Salvar")).toHaveProperty("disabled", true)
  await userEvent.click(button("Descartar a minha e ver a nova"))
  await userEvent.click(button("Editar"))
  expect(field("Descrição").value).toBe("Outra")
})

it("quem deixou de operar agentes ainda apaga a credencial que deixou", async () => {
  list([server({ level: "person", blocked: "team" })], { canEdit: false })
  api.deleteMcpServer.mockResolvedValue(undefined)
  renderWithQuery(<McpServersBlock level="me" />)
  await open()
  expect(screen.getByText("não chega a todas as sandboxes")).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Editar" })).toBeNull()
  await userEvent.click(button("Apagar o servidor docs"))
  await userEvent.click(await screen.findByRole("button", { name: "Apagar" }))
  await waitFor(() => expect(api.deleteMcpServer).toHaveBeenCalledWith("m1"))
})

const ISSUER = "https://login.example.com"
const login = (p: Partial<McpLogin> = {}): McpLogin => ({
  state: "connected",
  scopes: ["docs:ler"],
  wanted: [],
  unattended: false,
  ...p,
})
const oauth = (p: Partial<McpServer> = {}) =>
  server({ auth: "oauth", headers: [], issuer: ISSUER, login: login({ state: "none", scopes: [] }), ...p })
const found = (p: Partial<McpLoginFound> = {}): McpLoginFound => ({
  issuer: ISSUER,
  host: "login.example.com",
  scopes: ["docs:ler"],
  client: "automatic",
  callbackUrl: "https://agentes.example.com/api/auth/mcp/m1",
  approved: false,
  ...p,
})

it("cadastra com o login de cada pessoa e um client informado à mão", async () => {
  list([])
  api.createMcpServer.mockResolvedValue(oauth({ issuer: undefined, blocked: "issuer" }))
  renderWithQuery(<McpServersBlock level="team-web" />)
  await screen.findByText("Nenhum servidor neste perfil.")
  await userEvent.click(button("Novo servidor"))
  await userEvent.type(field("Nome"), "docs")
  await userEvent.type(field("Descrição"), "Busca")
  await userEvent.type(field("Endereço"), "https://mcp.example.com/mcp")
  await userEvent.click(screen.getByRole("combobox", { name: "Credencial" }))
  await userEvent.click(await screen.findByRole("option", { name: "A conta de cada pessoa (OAuth)" }))
  expect(screen.queryByLabelText("Nome do cabeçalho 1")).toBeNull()
  expect(screen.getByText(/aparece aqui depois de salvar/)).toBeTruthy()
  await userEvent.type(field("Permissões (opcional)"), "docs:ler docs:listar")
  expect(field("Client secret").disabled).toBe(true)
  await userEvent.type(field("Client ID"), "acme")
  await userEvent.type(field("Client secret"), "s3")
  expect(field("Client secret").type).toBe("password")
  await userEvent.click(button("Cadastrar servidor"))
  await waitFor(() =>
    expect(api.createMcpServer).toHaveBeenCalledWith(
      "team-web",
      expect.objectContaining({
        auth: "oauth",
        headers: [],
        scopes: ["docs:ler", "docs:listar"],
        clientId: "acme",
        clientSecret: "s3",
      })
    )
  )
  await waitFor(() =>
    expect(toast.success).toHaveBeenCalledWith("Servidor docs salvo", {
      description: "Teste para conferir e aprovar o endereço de login.",
    })
  )
})

it("não oferece o login de cada pessoa se as regras não aceitam", async () => {
  list([], { logins: false })
  renderWithQuery(<McpServersBlock level="team-web" />)
  await screen.findByText("Nenhum servidor neste perfil.")
  await userEvent.click(button("Novo servidor"))
  await userEvent.click(screen.getByRole("combobox", { name: "Credencial" }))
  const option = await screen.findByRole("option", { name: /as regras não aceitam/ })
  expect(option.getAttribute("aria-disabled")).toBe("true")
})

it("mostra o endereço de login que o servidor indicou e só o aprova a pedido", async () => {
  list([oauth({ issuer: undefined, blocked: "issuer" })])
  api.testMcpServer.mockResolvedValue({ tools: [], login: found() })
  api.approveMcpIssuer.mockResolvedValue(oauth())
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  expect(screen.getByText(/Falta aprovar o endereço de login/)).toBeTruthy()
  // Antes da aprovação, ninguém se conecta.
  expect(screen.queryByRole("button", { name: "Conectar a docs" })).toBeNull()
  await userEvent.click(button("Testar"))
  const address = within(await screen.findByRole("group", { name: "Endereço de login" }))
  expect(address.getByText(ISSUER)).toBeTruthy()
  expect(address.getByText("sozinha, pelo cadastro automático")).toBeTruthy()
  list([oauth()])
  await userEvent.click(button("Aprovar este endereço"))
  await waitFor(() => expect(api.approveMcpIssuer).toHaveBeenCalledWith("m1", found()))
  expect(await screen.findByRole("button", { name: "Conectar a docs" })).toBeTruthy()
  expect(screen.queryByRole("group", { name: "Endereço de login" })).toBeNull()
})

it("diz quando o login mudou, e quando falta informar o client", async () => {
  list([oauth()])
  api.testMcpServer
    .mockResolvedValueOnce({
      tools: [],
      reason: "login_changed",
      login: found({ issuer: "https://outro.example.net" }),
    })
    .mockResolvedValueOnce({ tools: [], login: found({ client: "none" }) })
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  await userEvent.click(button("Testar"))
  expect(await screen.findByText(/passou a indicar outro endereço/)).toBeTruthy()
  expect(screen.getByText("Aprovado antes")).toBeTruthy()
  expect(screen.getByText(/desfaz as conexões de todos/)).toBeTruthy()
  await userEvent.click(button("Testar"))
  expect(await screen.findByText(/não cadastra a plataforma sozinho/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Aprovar este endereço" })).toBeNull()
})

it("só sai para o login depois de mostrar em que endereço a pessoa vai autorizar", async () => {
  list([oauth()], { canEdit: false, canDelete: false })
  api.connectMcp.mockResolvedValue({
    url: "https://entrar.example.net/authorize?state=x",
    host: "entrar.example.net",
    issuer: ISSUER,
    scopes: ["docs:ler"],
  })
  renderWithQuery(<McpServersBlock level="organization" />)
  expect(await screen.findByText("falta conectar")).toBeTruthy()
  await open()
  await userEvent.click(button("Conectar a docs"))
  const dialog = within(await screen.findByRole("alertdialog"))
  expect(dialog.getByText("entrar.example.net")).toBeTruthy()
  expect(dialog.getByText(ISSUER)).toBeTruthy()
  expect(dialog.getByText("docs:ler")).toBeTruthy()
  expect(leaveTo).not.toHaveBeenCalled()
  await userEvent.click(dialog.getByRole("button", { name: "Ir para a autorização" }))
  expect(leaveTo).toHaveBeenCalledWith("https://entrar.example.net/authorize?state=x")
})

it.each([
  ["revoked", "success", /desfeita, e o acesso, revogado/],
  ["failed", "warning", /não confirmou a revogação/],
  ["manual", "warning", /desfeita só na plataforma/],
] as const)("ao desfazer, diz o que houve no servidor de login: %s", async (revocation, kind, message) => {
  list([oauth({ login: login() })])
  api.disconnectMcp.mockResolvedValue({ revocation, issuer: ISSUER })
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  expect(screen.getByText("Conectada")).toBeTruthy()
  expect(screen.queryByRole("button", { name: /Conectar/ })).toBeNull()
  await userEvent.click(button("Desfazer a conexão a docs"))
  await userEvent.click(await screen.findByRole("button", { name: "Desfazer" }))
  await waitFor(() => expect(toast[kind].mock.calls[0][0]).toMatch(message))
  expect(api.disconnectMcp).toHaveBeenCalledWith("m1")
})

it("explica por que autorizar de novo e deixa a pessoa liberar as tarefas", async () => {
  list([
    oauth({
      unattended: true,
      login: login({ state: "reconnect", reason: "client", wanted: ["docs:escrever"] }),
    }),
  ])
  api.setMcpLoginTasks.mockResolvedValue(login({ unattended: true }))
  renderWithQuery(<McpServersBlock level="team-web" />)
  expect(await screen.findByText("conecte de novo")).toBeTruthy()
  await open()
  expect(screen.getByText(/O cadastro da plataforma no servidor de login mudou/)).toBeTruthy()
  expect(screen.getByText("docs:escrever")).toBeTruthy()
  expect(button("Conectar de novo a docs")).toBeTruthy()
  await userEvent.click(screen.getByRole("switch", { name: "Usar a sua conta sem ninguém por perto" }))
  await waitFor(() => expect(api.setMcpLoginTasks).toHaveBeenCalledWith("m1", true))
})

it("com as regras fechadas, a conexão só pode ser desfeita", async () => {
  list([oauth({ blocked: "logins", login: login({ state: "expired" }) })], { logins: false })
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  expect(screen.getByText(/As regras não aceitam servidores com o login de cada pessoa/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: /^Conectar/ })).toBeNull()
  expect(button("Desfazer a conexão a docs")).toBeTruthy()
})

it("avisa que mudar o endereço desfaz as conexões", async () => {
  list([oauth({ clientId: "acme" })])
  api.updateMcpServer.mockResolvedValue(oauth())
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  await userEvent.click(button("Editar"))
  expect(screen.queryByText(/Salvar desfaz as conexões/)).toBeNull()
  await userEvent.type(field("Endereço"), "/v2")
  expect(screen.getByText(/Salvar desfaz as conexões/)).toBeTruthy()
  await userEvent.click(button("Salvar"))
  await waitFor(() =>
    expect(api.updateMcpServer).toHaveBeenCalledWith(
      "m1",
      // Sem escrever o segredo, fica o que está no cofre.
      expect.not.objectContaining({ clientSecret: expect.anything() })
    )
  )
})

it("mostra o retorno deste servidor e pede de novo o segredo que se perdeu", async () => {
  const callbackUrl = "https://agentes.example.com/api/auth/mcp/m1"
  list([oauth({ clientId: "acme", hasSecret: true, callbackUrl })])
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  await userEvent.click(button("Editar"))
  expect(screen.getByText(callbackUrl)).toBeTruthy()
  expect(field("Client secret").required).toBe(false)
  await userEvent.type(field("Endereço"), "/v2")
  expect(field("Client secret").required).toBe(true)
  expect(screen.getByText(/era do endereço de antes/)).toBeTruthy()
})

it("depois de restaurar um backup, diz que o segredo não está guardado", async () => {
  list([oauth({ clientId: "acme", hasSecret: true, ready: false, blocked: "secret" })])
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  await userEvent.click(button("Editar"))
  expect(field("Client secret").required).toBe(true)
  expect(screen.getByText(/O de antes não está guardado/)).toBeTruthy()
})

it("não oferece aprovar com o client de outro login, e mostra um acesso mais amplo", async () => {
  list([oauth({ clientId: "acme", loginHost: "login.example.com" })])
  api.testMcpServer
    .mockResolvedValueOnce({
      tools: [],
      reason: "login_changed",
      login: found({ issuer: "https://outro.example.net", client: "other" }),
    })
    .mockResolvedValueOnce({
      tools: [],
      reason: "login_changed",
      login: found({ host: "entrar.example.net", resource: "https://mcp.example.com" }),
    })
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  await userEvent.click(button("Testar"))
  expect(await screen.findByText(/informe o client dele em Editar/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Aprovar este endereço" })).toBeNull()
  await userEvent.click(button("Testar"))
  expect(await screen.findByText("https://mcp.example.com")).toBeTruthy()
  expect(screen.getByText(/um acesso mais amplo/)).toBeTruthy()
  expect(screen.getByText(/se é mesmo/).textContent).toMatch(/entrar\.example\.net e se o servidor de login é login\./)
  expect(button("Aprovar este endereço")).toBeTruthy()
  // Só trocar o servidor de login desfaz as conexões.
  expect(screen.queryByText(/desfaz as conexões de todos/)).toBeNull()
})

it("diz a quem cuida, e a quem usa, que o servidor de login recusa o client", async () => {
  const refused = oauth({
    loginProblem: "client",
    loginHost: "entrar.example.net",
    loginResource: "https://mcp.example.com",
  })
  list([refused])
  const view = renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  expect(screen.getByText(/informe o novo em Editar/)).toBeTruthy()
  expect(screen.getByText("entrar.example.net")).toBeTruthy()
  expect(screen.getByText("https://mcp.example.com")).toBeTruthy()
  view.unmount()
  list([refused], { canEdit: false, canDelete: false })
  renderWithQuery(<McpServersBlock level="team-web" />)
  await open()
  expect(screen.getByText(/já foi avisado/)).toBeTruthy()
})
