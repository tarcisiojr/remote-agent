import { screen } from "@testing-library/react"
import { expect, it, vi } from "vitest"

import { account, renderWithQuery, TEAM_WEB } from "@/test/render"
import { useStoppedAccounts } from "./use-connections"

const { api } = vi.hoisted(() => ({ api: { listConnections: vi.fn(), listTeamAccounts: vi.fn() } }))
vi.mock("@/lib/api", () => ({ api }))

function Stopped() {
  return <p>{useStoppedAccounts().map((c) => c.name)}</p>
}

it("junta às da pessoa as paradas dos times de que ela cuida", async () => {
  const stopped = { teamId: "team-web", auth: "installation", reconnect: "removed" } as const
  api.listConnections.mockResolvedValue([account()])
  api.listTeamAccounts.mockImplementation(async (id: string) => ({
    rules: { enabled: id === "team-web", anyRepo: false },
    items: [account({ id, name: `Robô de ${id}`, ...stopped })],
  }))
  const manages = (id: string) => ({ ...TEAM_WEB, id, can: ["team:view", "team:accounts_manage"] })
  renderWithQuery(<Stopped />, { teams: [manages("team-web"), manages("desligado"), { ...TEAM_WEB, id: "outro" }] })
  // O time com as contas desligadas não espera ninguém, e o de que ela só participa nem é consultado.
  expect(await screen.findByText("Robô de team-web")).toBeInTheDocument()
  expect(api.listTeamAccounts).not.toHaveBeenCalledWith("outro")
})
