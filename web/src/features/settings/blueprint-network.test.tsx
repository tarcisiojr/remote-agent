import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError } from "@/lib/api/types"
import type { BlueprintNetwork as Network } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { BlueprintNetwork } from "./blueprint-network"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getBlueprintNetwork: vi.fn(),
    setBlueprintNetwork: vi.fn(),
    clearBlueprintNetwork: vi.fn(),
    requestNetworkHost: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", async () => ({ api, ApiError: (await import("@/lib/api/types")).ApiError }))
vi.mock("sonner", () => ({ toast }))

const open: Network = {
  restricted: false,
  hosts: [],
  granted: [],
  revision: 0,
  warnings: [],
  editable: true,
  available: ["pypi.org", ".github.com"],
}
const listed: Network = {
  ...open,
  restricted: true,
  revision: 3,
  hosts: [
    { host: "pypi.org", status: "active" },
    { host: "repo.example.com", status: "outside" },
  ],
}

const show = () => {
  const onDirty = vi.fn()
  renderWithQuery(<BlueprintNetwork id="bp-1" name="API" onDirty={onDirty} />)
  return { user: userEvent.setup(), onDirty }
}
const save = () => screen.getByRole("button", { name: "Salvar rede" })
const include = async (user: ReturnType<typeof userEvent.setup>, host: string) =>
  user.type(screen.getByLabelText("Incluir destino"), `${host}{Enter}`)

beforeEach(() => {
  vi.clearAllMocks()
  api.getBlueprintNetwork.mockResolvedValue(open)
  api.setBlueprintNetwork.mockResolvedValue({
    ...listed,
    warnings: ["Projetos em Go precisam também de sum.golang.org."],
  })
  api.clearBlueprintNetwork.mockResolvedValue(undefined)
})

it("restringe aos destinos incluídos e mostra os avisos ao salvar", async () => {
  const { user, onDirty } = show()
  await user.click(await screen.findByRole("radio", { name: "Só estes destinos" }))
  expect(screen.getByText(/só falam com o agente/)).toBeTruthy()
  await include(user, "https://pypi.org/simple")
  await include(user, "repo.example.com")
  await include(user, "pypi.org") // repetido não entra
  const rows = within(screen.getByRole("list", { name: "Destinos da lista" })).getAllByRole("listitem")
  expect(rows.map((r) => r.textContent)).toEqual([
    "pypi.orgLiberado pela organização",
    "repo.example.comA organização não libera este destino",
  ])
  expect(onDirty).toHaveBeenLastCalledWith(true)
  await user.click(save())
  expect(api.setBlueprintNetwork).toHaveBeenCalledWith("bp-1", { hosts: ["pypi.org", "repo.example.com"], revision: 0 })
  expect(await screen.findByText(/sum.golang.org/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Salvar rede" })).toBeNull()
  expect(onDirty).toHaveBeenLastCalledWith(false)
})

it("recusa o que não é um domínio, sem apagar o que foi digitado", async () => {
  const { user } = show()
  await user.click(await screen.findByRole("radio", { name: "Só estes destinos" }))
  await include(user, "10.0.0.1")
  expect(screen.getByText(/Use um domínio/)).toBeTruthy()
  expect((screen.getByLabelText("Incluir destino") as HTMLInputElement).value).toBe("10.0.0.1")
})

it("começa com os da organização, tira um e devolve o foco ao campo", async () => {
  const { user } = show()
  await user.click(await screen.findByRole("radio", { name: "Só estes destinos" }))
  await user.click(screen.getByRole("button", { name: "Começar com os da organização" }))
  await user.click(screen.getByRole("button", { name: "Tirar pypi.org da lista" }))
  expect(document.activeElement).toBe(screen.getByLabelText("Incluir destino"))
  await user.click(save())
  expect(api.setBlueprintNetwork).toHaveBeenCalledWith("bp-1", { hosts: [".github.com"], revision: 0 })
})

it("confirma antes de voltar aos destinos da organização", async () => {
  api.getBlueprintNetwork.mockResolvedValue(listed)
  const { user } = show()
  await user.click(await screen.findByRole("radio", { name: "Os destinos da organização" }))
  await user.click(save())
  expect(api.clearBlueprintNetwork).not.toHaveBeenCalled()
  const dialog = await screen.findByRole("alertdialog")
  expect(within(dialog).getByText(/inclusive as abertas/)).toBeTruthy()
  api.getBlueprintNetwork.mockResolvedValue(open)
  await user.click(within(dialog).getByRole("button", { name: "Voltar aos da organização" }))
  await waitFor(() => expect(api.clearBlueprintNetwork).toHaveBeenCalledWith("bp-1", 3))
  expect(await screen.findByRole("radio", { name: "Os destinos da organização", checked: true })).toBeTruthy()
})

it("avisa que outra pessoa mudou a lista e carrega a atual", async () => {
  api.getBlueprintNetwork.mockResolvedValue(listed)
  api.setBlueprintNetwork.mockRejectedValue(new ApiError(409, "network_list_changed", "mudou"))
  const { user } = show()
  await user.click(await screen.findByRole("button", { name: "Tirar pypi.org da lista" }))
  api.getBlueprintNetwork.mockResolvedValue({ ...listed, revision: 4, hosts: [{ host: "ghcr.io", status: "active" }] })
  await user.click(save())
  expect(await screen.findByText(/Outra pessoa mudou esta lista/)).toBeTruthy()
  expect(save()).toHaveProperty("disabled", true)
  await user.click(screen.getByRole("button", { name: "Carregar a atual" }))
  expect(screen.getByText("ghcr.io")).toBeTruthy()
  expect(screen.queryByText("repo.example.com")).toBeNull()
})

it("mostra a recusa do servidor sem perder a mudança, e descarta quando a pessoa pede", async () => {
  api.setBlueprintNetwork.mockRejectedValue(
    new ApiError(409, "network_not_identified", "A plataforma ainda não reconhece")
  )
  const { user } = show()
  await user.click(await screen.findByRole("radio", { name: "Só estes destinos" }))
  await user.click(save())
  expect((await screen.findByRole("alert")).textContent).toContain("ainda não reconhece")
  await user.click(screen.getByRole("button", { name: "Descartar alterações" }))
  expect(screen.getByRole("radio", { name: "Os destinos da organização" })).toHaveProperty("checked", true)
  expect(screen.queryByRole("alert")).toBeNull()
})

it("mostra a lista a quem só usa, sem os controles", async () => {
  api.getBlueprintNetwork.mockResolvedValue({ ...listed, editable: false, available: undefined })
  show()
  expect(await screen.findByText("pypi.org")).toBeTruthy()
  expect(screen.queryByRole("radio")).toBeNull()
  expect(screen.queryByRole("button")).toBeNull()
})

it("deixa tentar de novo quando a rede não carrega", async () => {
  api.getBlueprintNetwork.mockRejectedValueOnce(new Error("fora")).mockResolvedValue({ ...open, editable: false })
  const { user } = show()
  await user.click(await screen.findByRole("button", { name: /Tentar/ }))
  expect(await screen.findByText("Usa os destinos da organização.")).toBeTruthy()
})

it("pede o que a organização não libera e mostra o que já foi pedido ou liberado", async () => {
  const until = "2027-03-23T12:00:00Z"
  api.getBlueprintNetwork.mockResolvedValue({
    ...listed,
    granted: [{ host: "so-aqui.example.com", expiresAt: until }, { host: "esquecido.example.com" }],
    hosts: [
      ...listed.hosts,
      { host: "pedido.example.com", status: "pending" },
      { host: "so-aqui.example.com", status: "active", granted: true, expiresAt: until },
    ],
  })
  api.requestNetworkHost.mockResolvedValue({ mine: true })
  const { user, onDirty } = show()
  expect(await screen.findByText("Aguardando quem administra")).toBeTruthy()
  expect(screen.getByText(/Liberado só aqui, até 23\/03/)).toBeTruthy()
  const extra = within(screen.getByRole("list", { name: "Liberados só a este blueprint" }))
  expect(extra.getAllByRole("listitem").map((i) => i.textContent)).toEqual(["esquecido.example.comsem prazo"])

  const ask = screen.getAllByRole("button", { name: /^Pedir liberação/ })
  expect(ask.map((b) => b.getAttribute("aria-label"))).toEqual(["Pedir liberação de repo.example.com"])
  await user.click(ask[0])
  await user.keyboard("bibliotecas internas")
  await user.click(screen.getByRole("button", { name: "Enviar pedido" }))
  await waitFor(() =>
    expect(api.requestNetworkHost).toHaveBeenCalledWith({
      blueprintId: "bp-1",
      host: "repo.example.com",
      reason: "bibliotecas internas",
    })
  )
  expect(api.setBlueprintNetwork).not.toHaveBeenCalled() // pedir não salva a lista
  expect(onDirty).not.toHaveBeenCalledWith(true)
})

it("quem só usa vê o que foi liberado, sem poder pedir por aqui", async () => {
  api.getBlueprintNetwork.mockResolvedValue({ ...open, editable: false, granted: [{ host: "a.example.com" }] })
  show()
  expect(await screen.findByText("a.example.com")).toBeTruthy()
  expect(screen.queryByRole("button")).toBeNull()
})

it("diz o que só as sandboxes de um time alcançam, no que foi salvo e no que acabou de entrar", async () => {
  api.getBlueprintNetwork.mockResolvedValue({
    ...listed,
    hosts: [
      { host: "a.example.com", status: "team", teams: ["Web"] },
      { host: "b.example.com", status: "team", teams: ["Web", "Dados"] },
    ],
    teamHosts: [
      { host: "a.example.com", team: "Web" },
      { host: "c.example.com", team: "Web" },
    ],
  })
  const { user } = show()
  expect(await screen.findByText("Só nas sandboxes do time Web")).toBeTruthy()
  expect(screen.getByText("Só nas sandboxes dos times Web, Dados")).toBeTruthy()
  expect(screen.getByRole("button", { name: "Pedir liberação de a.example.com" })).toBeTruthy()
  await include(user, "c.example.com")
  expect(screen.getAllByText("Só nas sandboxes do time Web")).toHaveLength(2)
})
