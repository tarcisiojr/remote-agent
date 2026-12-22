import { screen, waitFor } from "@testing-library/react"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery, TEAM_WEB } from "@/test/render"
import { TeamField } from "./team-field"

const { api } = vi.hoisted(() => ({ api: { getOrganization: vi.fn(), listTeams: vi.fn() } }))
vi.mock("@/lib/api", () => ({ api }))

const policy = (organization: boolean, team: boolean) => {
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: { maintainersEdit: organization } })
  api.listTeams.mockResolvedValue([{ id: "team-web", name: "Web", policy: { maintainersEdit: team } }])
}

const show = (value: string) =>
  renderWithQuery(<TeamField id="t" help="O time vê." risk="Eles editam." value={value} onChange={vi.fn()} />, {
    teams: [TEAM_WEB],
  })

beforeEach(() => vi.clearAllMocks())

it("só avisa do risco quando a organização e o time o deixam", async () => {
  policy(true, true)
  const view = show("team-web")
  expect(await screen.findByText("O time vê. Eles editam.")).toBeTruthy()
  view.unmount()
  for (const [organization, team] of [
    [false, true],
    [true, false],
  ]) {
    policy(organization, team)
    const view = show("team-web")
    await waitFor(() => expect(api.listTeams).toHaveBeenCalled())
    expect(await screen.findByText("O time vê.")).toBeTruthy()
    view.unmount()
  }
})

it("não consulta a regra de um recurso pessoal", () => {
  show("")
  expect(screen.queryByText(/O time vê/)).toBeNull()
  expect(api.getOrganization).not.toHaveBeenCalled()
})
