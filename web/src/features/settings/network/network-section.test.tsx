import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { NetworkSection } from "./network-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listNetworkHosts: vi.fn(),
    listNetworkBlocks: vi.fn(),
    allowNetworkHost: vi.fn(),
    removeNetworkHost: vi.fn(),
    getNetworkIdentity: vi.fn(),
    listNetworkRequests: vi.fn(),
    approveNetworkRequest: vi.fn(),
    rejectNetworkRequest: vi.fn(),
    listNetworkGrants: vi.fn(),
    revokeNetworkGrant: vi.fn(),
    revokeTeamHost: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const pypi = { host: "pypi.org", allowed: true, source: "installation", acceptsUploads: true }
const maven = {
  host: ".maven.empresa.com.br",
  allowed: true,
  source: "admin",
  acceptsUploads: false,
  createdBy: "Ana",
  createdAt: new Date().toISOString(),
}

const opencode = { host: "opencode.ai", allowed: false, source: "agent", acceptsUploads: false }

beforeEach(() => {
  vi.clearAllMocks()
  api.listNetworkHosts.mockResolvedValue([pypi, maven, opencode])
  api.listNetworkBlocks.mockResolvedValue([
    { host: "evil.example", count: 3, lastAt: new Date().toISOString(), blueprints: ["API", "Web"] },
  ])
  api.getNetworkIdentity.mockResolvedValue({ state: "ok" })
  api.listNetworkRequests.mockResolvedValue([])
  api.listNetworkGrants.mockResolvedValue([])
  api.approveNetworkRequest.mockResolvedValue({})
  api.rejectNetworkRequest.mockResolvedValue({})
  api.revokeNetworkGrant.mockResolvedValue(undefined)
  api.allowNetworkHost.mockImplementation(async (host: string) => ({
    ...maven,
    host,
    acceptsUploads: host === "github.com",
  }))
  api.removeNetworkHost.mockResolvedValue(undefined)
})

it("mostra destinos, origem e o aviso de envio", async () => {
  renderWithQuery(<NetworkSection />)
  const row = (await screen.findByText("pypi.org")).closest("li")!
  expect(within(row).getByText("Da instalação")).toBeTruthy()
  expect(within(row).getByText("aceita envio")).toBeTruthy()
  expect(screen.getByText(/Liberado por Ana/)).toBeTruthy()
  expect(screen.getByText(/3 tentativas/)).toBeTruthy()
  expect(screen.getByText("Nos blueprints API, Web")).toBeTruthy()
})

it("libera um domínio digitado e avisa quando ele aceita envio", async () => {
  const user = userEvent.setup()
  renderWithQuery(<NetworkSection />)
  await user.type(screen.getByLabelText("Domínio ou URL"), "github.com")
  await user.click(screen.getByRole("button", { name: "Liberar" }))
  await waitFor(() => expect(api.allowNetworkHost).toHaveBeenCalledWith("github.com"))
  expect(toast.success).toHaveBeenCalledWith("github.com liberado", {
    description: expect.stringContaining("aceita envio"),
  })
  expect((screen.getByLabelText("Domínio ou URL") as HTMLInputElement).value).toBe("")
})

it("libera um recusado com um toque", async () => {
  const user = userEvent.setup()
  renderWithQuery(<NetworkSection />)
  await user.click(await screen.findByRole("button", { name: "Liberar evil.example" }))
  await waitFor(() => expect(api.allowNetworkHost).toHaveBeenCalledWith("evil.example"))
})

it("desliga um destino da instalação e remove um liberado", async () => {
  const user = userEvent.setup()
  renderWithQuery(<NetworkSection />)
  await user.click(await screen.findByRole("switch", { name: "Permitir pypi.org" }))
  await waitFor(() => expect(api.removeNetworkHost).toHaveBeenCalledWith("pypi.org"))
  await user.click(screen.getByRole("button", { name: "Remover .maven.empresa.com.br" }))
  await user.click(await screen.findByRole("button", { name: "Remover" }))
  await waitFor(() => expect(api.removeNetworkHost).toHaveBeenCalledWith(".maven.empresa.com.br"))
})

it("mostra o erro do servidor ao liberar", async () => {
  api.allowNetworkHost.mockRejectedValue(new Error("com.br é um sufixo público"))
  const user = userEvent.setup()
  renderWithQuery(<NetworkSection />)
  await user.type(screen.getByLabelText("Domínio ou URL"), "com.br{Enter}")
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("filtra quando há muitos destinos e explica a lista vazia de recusados", async () => {
  api.listNetworkHosts.mockResolvedValue(
    Array.from({ length: 10 }, (_, i) => ({ ...pypi, host: `h${i}.example`, acceptsUploads: false }))
  )
  api.listNetworkBlocks.mockResolvedValue([])
  const user = userEvent.setup()
  renderWithQuery(<NetworkSection />)
  await user.type(await screen.findByLabelText("Filtrar destinos"), "h3")
  expect(screen.getByText("h3.example")).toBeTruthy()
  expect(screen.queryByText("h4.example")).toBeNull()
  await user.type(screen.getByLabelText("Filtrar destinos"), "zz")
  expect(screen.getByText("Nenhum destino com esse nome.")).toBeTruthy()
  expect(screen.getByText(/Quando um agente tentar/)).toBeTruthy()
})

it("mostra os destinos dos agentes, que o administrador pode desligar", async () => {
  renderWithQuery(<NetworkSection />)
  const row = (await screen.findByText("opencode.ai")).closest("li")!
  expect(within(row).getByText("De um agente homologado, desligado")).toBeTruthy()
  await userEvent.click(within(row).getByRole("switch", { name: "Permitir opencode.ai" }))
  await waitFor(() => expect(api.allowNetworkHost).toHaveBeenCalledWith("opencode.ai"))
})

const request = {
  id: "nrq-1",
  blueprintId: "bp-api",
  blueprint: "API",
  host: ".repo.example.com",
  reason: "Bibliotecas internas",
  requestedBy: "Bia",
  mine: false,
  status: "pending",
  acceptsUploads: true,
  outsideList: true,
  createdAt: new Date().toISOString(),
  expiresAt: new Date().toISOString(),
}

it("sem pedidos, liberações nem falha, nada disso aparece", async () => {
  renderWithQuery(<NetworkSection />)
  await screen.findByText("pypi.org")
  for (const title of ["Pedidos", "Liberados por blueprint e por time"]) {
    expect(screen.queryByRole("heading", { name: title })).toBeNull()
  }
  expect(screen.queryByText(/não reconhece/)).toBeNull()
})

it("avisa quando o proxy não reconhece as sandboxes", async () => {
  api.getNetworkIdentity.mockResolvedValue({ state: "failing" })
  renderWithQuery(<NetworkSection />)
  expect(await screen.findByText("O proxy não reconhece as sandboxes pela rede")).toBeTruthy()
})

it("aprova por 90 dias, depois de dizer a quem vale e que o destino recebe arquivos", async () => {
  const user = userEvent.setup()
  api.listNetworkRequests.mockResolvedValue([request, { ...request, id: "nrq-2", status: "rejected", host: "b.com" }])
  renderWithQuery(<NetworkSection />)
  const list = within(await screen.findByRole("list", { name: "Pedidos à espera" }))
  expect(list.getAllByRole("listitem")).toHaveLength(1)
  expect(list.getByText(/^Bia, para o blueprint API/)).toBeTruthy()
  expect(list.getByText(/A lista deste blueprint não inclui/)).toBeTruthy()
  await user.click(list.getByRole("button", { name: "Aprovar .repo.example.com para o blueprint API" }))
  const form = within(screen.getByRole("form", { name: "Aprovar .repo.example.com" }))
  expect(form.getByText(/Todas as pessoas que usam o blueprint API/)).toHaveTextContent("todos os subdomínios")
  expect(form.getByText(/recebe arquivos de qualquer pessoa/)).toBeTruthy()
  api.listNetworkRequests.mockResolvedValue([])
  await user.click(form.getByRole("button", { name: "Aprovar pedido" }))
  await waitFor(() => expect(api.approveNetworkRequest).toHaveBeenCalledWith("nrq-1", { days: 90, note: "" }))
  await waitFor(() => expect(screen.getByText(".repo.example.com liberado para o blueprint API.")).toHaveFocus())
})

it("sem prazo é uma escolha, e recusar leva um recado", async () => {
  const user = userEvent.setup()
  api.listNetworkRequests.mockResolvedValue([{ ...request, mine: true }])
  renderWithQuery(<NetworkSection />)
  await user.click(await screen.findByRole("button", { name: /^Aprovar / }))
  await user.click(screen.getByRole("combobox", { name: "Por quanto tempo" }))
  await user.click(await screen.findByRole("option", { name: "Sem prazo" }))
  api.approveNetworkRequest.mockRejectedValue(new Error("já respondido"))
  await user.click(screen.getByRole("button", { name: "Aprovar pedido" }))
  await waitFor(() => expect(api.approveNetworkRequest).toHaveBeenCalledWith("nrq-1", { forever: true, note: "" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())

  await user.click(screen.getByRole("button", { name: "Cancelar" }))
  await user.click(screen.getByRole("button", { name: /^Recusar / }))
  await user.keyboard("use o pypi.org{Enter}")
  await waitFor(() => expect(api.rejectNetworkRequest).toHaveBeenCalledWith("nrq-1", "use o pypi.org"))
})

it("mostra o prazo das liberações e encerra com confirmação", async () => {
  const user = userEvent.setup()
  const grant = { ...request, createdBy: "Caio", expiresAt: "2027-03-23T12:00:00Z" }
  api.listNetworkGrants.mockResolvedValue([
    grant,
    { ...grant, host: "b.com", expiresAt: undefined, outsideList: false },
  ])
  renderWithQuery(<NetworkSection />)
  const list = within(await screen.findByRole("list", { name: "Liberados por blueprint e por time" }))
  expect(list.getByText(/Blueprint API, até 23\/03.*por Caio/)).toBeTruthy()
  expect(list.getByText("Blueprint API, sem prazo, por Caio")).toBeTruthy()
  expect(list.getAllByText(/ainda não vale/)).toHaveLength(1)
  await user.click(list.getByRole("button", { name: "Encerrar b.com no blueprint API" }))
  await user.click(await screen.findByRole("button", { name: "Encerrar" }))
  await waitFor(() => expect(api.revokeNetworkGrant).toHaveBeenCalledWith("bp-api", "b.com"))
})

it("o pedido de um time que leva à rede interna aparece em destaque, sem o endereço", async () => {
  const user = userEvent.setup()
  const forTeam = { ...request, blueprintId: "", blueprint: "", teamId: "team-web", team: "Web", outsideList: false }
  api.listNetworkRequests.mockResolvedValue([
    { ...forTeam, host: "git.interno.example.com", internal: true, acceptsUploads: false },
    { ...request, id: "nrq-2" },
  ])
  renderWithQuery(<NetworkSection />)
  const [inside, other] = within(await screen.findByRole("list", { name: "Pedidos à espera" })).getAllByRole("listitem")
  expect(within(inside).getByText(/^Bia, para o time Web/)).toBeTruthy()
  expect(within(inside).getByRole("note")).toHaveTextContent("Leva à rede interna da empresa")
  expect(within(other).queryByRole("note")).toBeNull()
  await user.click(within(inside).getByRole("button", { name: "Aprovar git.interno.example.com para o time Web" }))
  expect(within(inside).getByText(/As sandboxes do time Web passam a alcançar/)).toBeTruthy()
})

it("encerra a liberação de um time", async () => {
  const user = userEvent.setup()
  api.listNetworkGrants.mockResolvedValue([
    {
      ...request,
      blueprintId: "",
      blueprint: "",
      teamId: "team-web",
      team: "Web",
      host: "b.com",
      createdBy: "Caio",
      expiresAt: undefined,
      outsideList: false,
    },
  ])
  renderWithQuery(<NetworkSection />)
  expect(await screen.findByText("Time Web, sem prazo, por Caio")).toBeTruthy()
  await user.click(screen.getByRole("button", { name: "Encerrar b.com no time Web" }))
  await user.click(await screen.findByRole("button", { name: "Encerrar" }))
  await waitFor(() => expect(api.revokeTeamHost).toHaveBeenCalledWith("team-web", "b.com"))
})
