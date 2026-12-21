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
  api.listNetworkBlocks.mockResolvedValue([{ host: "evil.example", count: 3, lastAt: new Date().toISOString() }])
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
