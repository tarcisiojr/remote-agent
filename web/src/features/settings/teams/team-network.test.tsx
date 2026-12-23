import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Team } from "@/lib/api"
import { ANA, renderWithQuery } from "@/test/render"
import { TeamNetwork } from "./team-network"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getTeamNetwork: vi.fn(),
    revokeTeamHost: vi.fn(),
    listNetworkRequests: vi.fn(),
    requestNetworkHost: vi.fn(),
    withdrawNetworkRequest: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const team = (...can: string[]) =>
  ({ id: "team-web", name: "Web", members: 2, can: ["team:network", ...can], policy: {} }) as unknown as Team
const member = team("team:network_request")
const admin = { ...ANA, can: ["network:manage"] }
const mine = {
  id: "nrq-1",
  blueprintId: "",
  blueprint: "",
  teamId: "team-web",
  team: "Web",
  mine: true,
  status: "pending",
}

beforeEach(() => {
  vi.clearAllMocks()
  api.getTeamNetwork.mockResolvedValue({
    hosts: [{ host: "a.example.com", expiresAt: "2027-03-23T12:00:00Z" }, { host: "b.example.com" }],
    waiting: ["c.example.com", "d.example.com"],
  })
  api.listNetworkRequests.mockResolvedValue([{ ...mine, host: "d.example.com" }])
  api.requestNetworkHost.mockResolvedValue({ ...mine, host: "e.example.com" })
  api.withdrawNetworkRequest.mockResolvedValue(undefined)
  api.revokeTeamHost.mockResolvedValue(undefined)
})

it("mostra os destinos, o prazo e o que espera, sem repetir os pedidos da pessoa", async () => {
  renderWithQuery(<TeamNetwork team={member} />)
  const mineList = within(await screen.findByRole("list", { name: "Seus pedidos" }))
  expect(mineList.getByText("d.example.com")).toBeTruthy()
  const list = within(screen.getByRole("list", { name: "Destinos do time Web" }))
  expect(list.getAllByRole("listitem")).toHaveLength(3)
  expect(list.getByText(/^Liberado até 23\/03/)).toBeTruthy()
  expect(list.getByText("Liberado sem prazo")).toBeTruthy()
  expect(screen.queryByRole("button", { name: /^Encerrar/ })).toBeNull()
})

it("quem é do time pede um destino, só pelo teclado", async () => {
  const user = userEvent.setup()
  renderWithQuery(<TeamNetwork team={member} />)
  const ask = await screen.findByRole("button", { name: "Pedir destino" })
  ask.focus()
  await user.keyboard("{Enter}")
  expect(screen.getByLabelText("Destino")).toHaveFocus()
  await user.keyboard("nada")
  await user.type(screen.getByLabelText("Para que serve"), "imagens do time")
  expect(screen.getByRole("button", { name: "Enviar pedido" })).toBeDisabled()
  await user.clear(screen.getByLabelText("Destino"))
  await user.type(screen.getByLabelText("Destino"), "https://E.example.com/v2")
  await user.click(screen.getByRole("button", { name: "Enviar pedido" }))
  await waitFor(() =>
    expect(api.requestNetworkHost).toHaveBeenCalledWith({
      teamId: "team-web",
      host: "e.example.com",
      reason: "imagens do time",
    })
  )
  await waitFor(() => expect(screen.getByRole("heading", { name: "Rede do time" })).toHaveFocus())
})

it("quem administra encerra, e não pede por um time que não é o seu", async () => {
  const user = userEvent.setup()
  api.listNetworkRequests.mockResolvedValue([])
  renderWithQuery(<TeamNetwork team={team()} />, admin)
  await user.click(await screen.findByRole("button", { name: "Encerrar a.example.com no time Web" }))
  await user.click(await screen.findByRole("button", { name: "Encerrar" }))
  await waitFor(() => expect(api.revokeTeamHost).toHaveBeenCalledWith("team-web", "a.example.com"))
  expect(screen.queryByRole("button", { name: "Pedir destino" })).toBeNull()

  api.revokeTeamHost.mockRejectedValue(new Error("fora"))
  await user.click(await screen.findByRole("button", { name: "Encerrar b.example.com no time Web" }))
  await user.click(await screen.findByRole("button", { name: "Encerrar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("sem destinos, diz o que vale; com falha, deixa tentar de novo", async () => {
  api.listNetworkRequests.mockResolvedValue([])
  api.getTeamNetwork.mockRejectedValueOnce(new Error("fora"))
  renderWithQuery(<TeamNetwork team={member} />)
  api.getTeamNetwork.mockResolvedValue({ hosts: [], waiting: [] })
  await userEvent.click(await screen.findByRole("button", { name: /Tentar/ }))
  expect(await screen.findByText(/usam os da organização/)).toBeTruthy()
})
