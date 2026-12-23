import { useQuery } from "@tanstack/react-query"
import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type McpServer } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { McpServersBlock } from "./mcp-servers-block"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listMcpServers: vi.fn(),
    listAgents: vi.fn(),
    createMcpServer: vi.fn(),
    updateMcpServer: vi.fn(),
    deleteMcpServer: vi.fn(),
    testMcpServer: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", async (original) => ({ ...(await original<typeof import("@/lib/api")>()), api }))
vi.mock("sonner", () => ({ toast }))

const server = (p: Partial<McpServer> = {}): McpServer => ({
  id: "m1",
  level: "team",
  name: "docs",
  description: "Busca na documentação",
  url: "https://mcp.example.com/mcp",
  headers: ["Authorization"],
  tools: [],
  enabled: true,
  unattended: false,
  ready: true,
  changed: [],
  version: 4,
  savedBy: "Ana",
  createdAt: "2026-12-20T12:00:00Z",
  updatedAt: "2026-12-20T12:00:00Z",
  ...p,
})
const list = (items: McpServer[], p = {}) =>
  api.listMcpServers.mockResolvedValue({ items, canEdit: true, canDelete: true, limit: 10, allowed: true, ...p })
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
      headers: [{ name: "Authorization", value: "Bearer abc" }],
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
