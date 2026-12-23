import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { SandboxBlock } from "@/lib/api"
import type { SandboxView } from "@/features/sessions/model"
import { renderWithQuery } from "@/test/render"
import { BlockedHostsNotice } from "./blocked-hosts"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getSandboxNetwork: vi.fn(),
    listNetworkRequests: vi.fn(),
    requestNetworkHost: vi.fn(),
    withdrawNetworkRequest: vi.fn(),
    getBlueprintNetwork: vi.fn(),
    setBlueprintNetwork: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const block = (host: string, next: SandboxBlock["next"], cause: SandboxBlock["cause"] = "organization") => ({
  host,
  next,
  cause,
  count: 1,
  lastAt: new Date().toISOString(),
})
const seen = (...blocks: ReturnType<typeof block>[]) =>
  api.getSandboxNetwork.mockResolvedValue({ blueprintId: "bp-api", blueprint: "API", for: ["blueprint"], blocks })
const mine = { id: "nrq-1", blueprintId: "bp-api", blueprint: "API", host: "a.example.com", mine: true }

const sandbox = { id: "sbx-1", label: "Login", can: ["sandbox:network"] } as unknown as SandboxView
const open = async () => {
  const user = userEvent.setup()
  renderWithQuery(<BlockedHostsNotice sandbox={sandbox} />)
  await user.click(await screen.findByRole("button", { name: /recusados? em Login$/ }))
  return { user, dialog: within(await screen.findByRole("dialog")) }
}

beforeEach(() => {
  vi.clearAllMocks()
  seen(block("repo.example.com", "request"))
  api.listNetworkRequests.mockResolvedValue([])
  api.requestNetworkHost.mockResolvedValue({ ...mine, status: "pending" })
  api.withdrawNetworkRequest.mockResolvedValue(undefined)
})

it("sem nada recusado, não ocupa espaço", async () => {
  seen()
  const { container } = renderWithQuery(<BlockedHostsNotice sandbox={sandbox} />)
  await waitFor(() => expect(api.getSandboxNetwork).toHaveBeenCalled())
  expect(container.textContent).toBe("")
})

it("quem não é dono não pergunta", () => {
  renderWithQuery(<BlockedHostsNotice sandbox={{ ...sandbox, can: ["sandbox:view"] } as SandboxView} />)
  expect(api.getSandboxNetwork).not.toHaveBeenCalled()
})

it("diz o próximo passo de cada destino", async () => {
  seen(
    block("a.example.com", "ask", "blueprint"),
    block("b.example.com", "pending"),
    block("c.example.com", "none", "limit"),
    block("d.example.com", "none"),
    block("e.example.com", "none", "address"),
    block("f.example.com", "none", "wildcard")
  )
  const { dialog } = await open()
  expect(await dialog.findByText(/Fale com quem cuida dele/)).toBeTruthy()
  expect(dialog.getByText(/Aguardando quem administra/)).toBeTruthy()
  expect(dialog.getByText(/crie uma sandbox nova/)).toBeTruthy()
  expect(dialog.getByText(/não usa mais o blueprint/)).toBeTruthy()
  expect(dialog.getByText(/aponta para a rede interna.*fale com quem administra/)).toBeTruthy()
  expect(dialog.getByText(/só um curinga o libera.*Quem administra pode liberar o nome completo/)).toBeTruthy()
  expect(dialog.queryByRole("button", { name: /Pedir|Incluir/ })).toBeNull()
})

it("pede a liberação com o motivo, só pelo teclado", async () => {
  const { user, dialog } = await open()
  const ask = await dialog.findByRole("button", { name: "Pedir liberação de repo.example.com" })
  ask.focus()
  await user.keyboard("{Enter}")
  const reason = dialog.getByLabelText("Para que serve")
  expect(reason).toHaveFocus()
  await user.keyboard("curto")
  expect(dialog.getByRole("button", { name: "Enviar pedido" })).toBeDisabled()
  await user.keyboard(" demais para valer")
  await user.tab()
  await user.keyboard("{Enter}")
  await waitFor(() =>
    expect(api.requestNetworkHost).toHaveBeenCalledWith({
      blueprintId: "bp-api",
      sandboxId: "sbx-1",
      host: "repo.example.com",
      reason: "curto demais para valer",
    })
  )
  // O foco não se perde com o botão que sumiu.
  await waitFor(() => expect(dialog.getByRole("heading", { name: "Destinos recusados" })).toHaveFocus())
})

it("Esc fecha o pedido, e não o diálogo; o erro mantém o que foi escrito", async () => {
  const { user, dialog } = await open()
  await user.click(await dialog.findByRole("button", { name: /^Pedir liberação/ }))
  api.requestNetworkHost.mockRejectedValue(new Error("Você já tem 20 pedidos à espera."))
  await user.type(dialog.getByLabelText("Para que serve"), "bibliotecas internas")
  await user.click(dialog.getByRole("button", { name: "Enviar pedido" }))
  expect(await dialog.findByText("Você já tem 20 pedidos à espera.")).toBeTruthy()
  expect(dialog.getByLabelText("Para que serve")).toHaveValue("bibliotecas internas")
  await user.click(dialog.getByLabelText("Para que serve"))
  await user.keyboard("{Escape}")
  expect(dialog.queryByLabelText("Para que serve")).toBeNull()
  expect(screen.getByRole("dialog")).toBeTruthy()
})

it("inclui na lista o que a organização já libera, sobre a revisão atual", async () => {
  seen(block("ghcr.io", "include", "blueprint"))
  api.getBlueprintNetwork.mockResolvedValue({
    restricted: true,
    hosts: [{ host: "pypi.org", status: "active" }],
    revision: 4,
  })
  api.setBlueprintNetwork.mockResolvedValue({ restricted: true })
  const { user, dialog } = await open()
  await user.click(await dialog.findByRole("button", { name: "Incluir ghcr.io na lista" }))
  await waitFor(() =>
    expect(api.setBlueprintNetwork).toHaveBeenCalledWith("bp-api", { hosts: ["pypi.org", "ghcr.io"], revision: 4 })
  )
  expect(toast.success).toHaveBeenCalled()
  api.setBlueprintNetwork.mockRejectedValue(new Error("mudou"))
  await user.click(await dialog.findByRole("button", { name: "Incluir ghcr.io na lista" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("não cria uma lista se o blueprint deixou de ter a dele", async () => {
  seen(block("ghcr.io", "include", "blueprint"))
  api.getBlueprintNetwork.mockResolvedValue({ restricted: false, hosts: [], revision: 0 })
  const { user, dialog } = await open()
  await user.click(await dialog.findByRole("button", { name: "Incluir ghcr.io na lista" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("ghcr.io já está liberado", expect.anything()))
  expect(api.setBlueprintNetwork).not.toHaveBeenCalled()
  // A recusa some: a tela pergunta de novo.
  await waitFor(() => expect(api.getSandboxNetwork.mock.calls.length).toBeGreaterThan(1))
})

it("mostra a resposta dos pedidos da pessoa e deixa retirar o que espera", async () => {
  api.listNetworkRequests.mockResolvedValue([
    { ...mine, status: "pending" },
    { ...mine, id: "nrq-2", host: "b.example.com", status: "rejected", note: "use o pypi.org" },
    { ...mine, id: "nrq-3", host: "c.example.com", status: "approved", outsideList: true },
    { ...mine, id: "nrq-4", host: "d.example.com", status: "expired" },
    { ...mine, id: "nrq-5", host: "alheio.example.com", mine: false, status: "pending" },
    { ...mine, id: "nrq-6", host: "outro.example.com", blueprintId: "bp-web", status: "pending" },
  ])
  const { user, dialog } = await open()
  const list = within(await dialog.findByRole("list", { name: "Seus pedidos" }))
  expect(list.getByText("Recusado: use o pypi.org")).toBeTruthy()
  expect(list.getByText("Aprovado, mas fora da lista deste blueprint")).toBeTruthy()
  expect(list.getByText("Venceu sem resposta")).toBeTruthy()
  expect(list.queryByText(/alheio|outro/)).toBeNull()
  await user.click(list.getByRole("button", { name: "Retirar o pedido de a.example.com" }))
  await waitFor(() => expect(api.withdrawNetworkRequest).toHaveBeenCalledWith("nrq-1"))
})

it("sem saber o que foi recusado, não inventa um aviso", async () => {
  api.getSandboxNetwork.mockRejectedValue(new Error("fora"))
  renderWithQuery(<BlockedHostsNotice sandbox={sandbox} />)
  await waitFor(() => expect(api.getSandboxNetwork).toHaveBeenCalled())
  expect(screen.queryByRole("button")).toBeNull()
})

const inTeam = (...blocks: ReturnType<typeof block>[]) =>
  api.getSandboxNetwork.mockResolvedValue({
    blueprintId: "bp-api",
    blueprint: "API",
    teamId: "team-web",
    team: "Web",
    for: ["team", "blueprint"],
    blocks,
  })

it("na sandbox de um time, pede o nome completo para o time ou para o blueprint", async () => {
  inTeam(block("git.interno.example.com", "request", "wildcard"))
  const { user, dialog } = await open()
  const ask = { sandboxId: "sbx-1", host: "git.interno.example.com", reason: "clonar as bibliotecas" }
  for (const [choice, target] of [
    ["As sandboxes do time Web", { teamId: "team-web" }],
    ["Quem usa o blueprint API", { blueprintId: "bp-api" }],
  ] as const) {
    await user.click(await dialog.findByRole("button", { name: "Pedir o nome completo git.interno.example.com" }))
    expect(dialog.getByRole("radio", { name: "As sandboxes do time Web" })).toBeChecked()
    await user.click(dialog.getByRole("radio", { name: choice }))
    await user.type(dialog.getByLabelText("Para que serve"), ask.reason)
    await user.click(dialog.getByRole("button", { name: "Enviar pedido" }))
    await waitFor(() => expect(api.requestNetworkHost).toHaveBeenLastCalledWith({ ...ask, ...target }))
    await waitFor(() => expect(dialog.queryByLabelText("Para que serve")).toBeNull())
  }
})

it("diz quais times da pessoa já alcançam o destino", async () => {
  seen(
    { ...block("a.example.com", "request"), teams: ["Web"] } as ReturnType<typeof block>,
    { ...block("b.example.com", "request"), teams: ["Web", "Dados"] } as ReturnType<typeof block>
  )
  const { dialog } = await open()
  expect(await dialog.findByText(/As sandboxes do time Web o alcançam/)).toBeTruthy()
  expect(dialog.getByText(/As sandboxes dos times Web, Dados o alcançam/)).toBeTruthy()
})

it("mostra os pedidos para o time e para o blueprint, e só os desta sandbox", async () => {
  inTeam(block("a.example.com", "pending"))
  api.listNetworkRequests.mockResolvedValue([
    { ...mine, status: "pending" },
    {
      ...mine,
      id: "nrq-2",
      blueprintId: "",
      blueprint: "",
      teamId: "team-web",
      team: "Web",
      host: "b.example.com",
      status: "approved",
    },
    {
      ...mine,
      id: "nrq-3",
      blueprintId: "",
      blueprint: "",
      teamId: "team-outro",
      team: "Outro",
      host: "c.example.com",
      status: "pending",
    },
  ])
  const { dialog } = await open()
  const list = within(await dialog.findByRole("list", { name: "Seus pedidos" }))
  expect(list.getByText("Para o time Web")).toBeTruthy()
  expect(list.getByText("Para o blueprint API")).toBeTruthy()
  expect(list.queryByText("c.example.com")).toBeNull()
})

it("diz qual time alcança o destino em qualquer situação", async () => {
  const teams = (host: string, ...of: Parameters<typeof block> extends [string, ...infer R] ? R : never) => ({
    ...block(host, ...of),
    teams: ["Web"],
  })
  seen(
    teams("a.example.com", "request", "wildcard"),
    teams("b.example.com", "pending", "wildcard"),
    teams("c.example.com", "pending"),
    teams("d.example.com", "none", "wildcard"),
    teams("e.example.com", "none")
  )
  const { dialog } = await open()
  expect(await dialog.findAllByText(/As sandboxes do time Web o alcançam: crie a sua lá/)).toHaveLength(5)
})
