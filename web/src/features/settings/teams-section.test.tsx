import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Team } from "@/lib/api"
import { ADMIN_CAN, renderWithQuery, TEAM_WEB } from "@/test/render"
import { TeamsSection } from "./teams-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getOrganization: vi.fn(),
    setOrganization: vi.fn(),
    listTeams: vi.fn(),
    createTeam: vi.fn(),
    updateTeam: vi.fn(),
    deleteTeam: vi.fn(),
    listTeamMembers: vi.fn(),
    addTeamMember: vi.fn(),
    setTeamMember: vi.fn(),
    removeTeamMember: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const ALL = ["team:edit", "team:members", "team:view"]
const web = (p: Partial<Team> = {}): Team => ({
  id: "team-web",
  name: "Web",
  policy: { maintainersEdit: true },
  members: 2,
  can: ALL,
  ...p,
})
const admin = { role: "admin" as const, can: ADMIN_CAN }
const SWITCH = "Maintainers agem no que é dos colegas de time"

beforeEach(() => {
  vi.clearAllMocks()
  for (const fn of Object.values(api)) fn.mockResolvedValue(undefined)
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: { maintainersEdit: true } })
  api.listTeams.mockResolvedValue([web()])
  api.listTeamMembers.mockResolvedValue([
    { userId: "ana", name: "Ana", email: "ana@example.com", role: "maintainer" },
    { userId: "bia", name: "Bia", email: "bia@example.com", role: "member" },
  ])
})

const openTeam = async () => userEvent.click(await screen.findByRole("button", { name: /^Web/ }))

async function confirm(button: string, action: string) {
  await userEvent.click(screen.getByRole("button", { name: button }))
  const dialog = await screen.findByRole("alertdialog")
  await userEvent.click(within(dialog).getByRole("button", { name: action }))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
}

it("cria o primeiro time", async () => {
  api.listTeams.mockResolvedValue([])
  renderWithQuery(<TeamsSection />, admin)
  expect(await screen.findByText(/Nenhum time ainda/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Novo time" }))
  expect(screen.getByRole("button", { name: "Criar time" })).toBeDisabled()
  await userEvent.type(screen.getByLabelText("Nome do time"), " Dados {Enter}")
  await waitFor(() => expect(api.createTeam).toHaveBeenCalledWith("Dados"))
  await waitFor(() => expect(screen.queryByLabelText("Nome do time")).toBeNull())
})

it("cuida dos membros", async () => {
  renderWithQuery(<TeamsSection />, { ...admin, teams: [{ ...TEAM_WEB, role: "maintainer", can: ALL }] })
  await openTeam()
  await userEvent.click(await screen.findByRole("combobox", { name: "Papel de Bia no time" }))
  await userEvent.click(await screen.findByRole("option", { name: "Maintainer" }))
  await waitFor(() => expect(api.setTeamMember).toHaveBeenCalledWith("team-web", "bia", "maintainer"))

  const email = screen.getByLabelText("E-mail")
  await userEvent.type(email, "leo")
  expect(screen.getByRole("button", { name: "Incluir" })).toBeDisabled()
  await userEvent.type(email, "@example.com{Enter}")
  await waitFor(() => expect(api.addTeamMember).toHaveBeenCalledWith("team-web", "leo@example.com", "member"))
  await waitFor(() => expect(email).toHaveValue(""))

  await confirm("Tirar Bia do time", "Tirar do time")
  await waitFor(() => expect(api.removeTeamMember).toHaveBeenCalledWith("team-web", "bia"))
  await confirm("Tirar Ana do time", "Sair do time")
  await waitFor(() => expect(api.removeTeamMember).toHaveBeenCalledWith("team-web", "ana"))
})

it("mostra o time a um membro sem deixar mudar nada", async () => {
  api.listTeams.mockResolvedValue([web({ can: ["team:share", "team:view"] })])
  renderWithQuery(<TeamsSection />, { teams: [TEAM_WEB] })
  expect(await screen.findByText("você é membro · 2 pessoas")).toBeTruthy()
  await openTeam()
  const members = await screen.findByRole("list", { name: "Membros de Web" })
  expect(within(members).getByText("Maintainer")).toBeTruthy()
  expect(screen.getAllByRole("button")).toHaveLength(1)
  expect(screen.queryByRole("switch")).toBeNull()
  expect(screen.queryByLabelText("E-mail")).toBeNull()
})

it("renomeia, restringe e apaga um time", async () => {
  renderWithQuery(<TeamsSection />, admin)
  await openTeam()
  const name = await screen.findByLabelText("Nome do time")
  await userEvent.clear(name)
  await userEvent.type(name, "Site{Enter}")
  await waitFor(() =>
    expect(api.updateTeam).toHaveBeenCalledWith("team-web", { name: "Site", policy: { maintainersEdit: true } })
  )
  await userEvent.click(screen.getAllByRole("switch", { name: SWITCH })[0])
  await waitFor(() =>
    expect(api.updateTeam).toHaveBeenLastCalledWith("team-web", { name: "Web", policy: { maintainersEdit: false } })
  )
  await userEvent.click(screen.getByRole("switch", { name: "Webhooks levam o que é do time" }))
  await waitFor(() =>
    expect(api.updateTeam).toHaveBeenLastCalledWith("team-web", {
      name: "Web",
      policy: { maintainersEdit: true, noWebhooks: true },
    })
  )
  await confirm("Apagar o time Web", "Apagar time")
  await waitFor(() => expect(api.deleteTeam).toHaveBeenCalledWith("team-web"))
})

it("o time não religa o que a organização desligou", async () => {
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: { maintainersEdit: false } })
  renderWithQuery(<TeamsSection />, admin)
  await openTeam()
  expect(await screen.findByText(/Desligado para toda a organização/)).toBeTruthy()
  const [team, organization] = screen.getAllByRole("switch", { name: SWITCH })
  expect(team).toHaveAttribute("aria-disabled", "true")
  expect(team).not.toBeChecked()
  await userEvent.click(organization)
  await waitFor(() =>
    expect(api.setOrganization).toHaveBeenCalledWith({ name: "Acme", policy: { maintainersEdit: true } })
  )
})

it("diz o que falhou", async () => {
  api.addTeamMember.mockRejectedValue(new Error("ninguém com esse e-mail"))
  const view = renderWithQuery(<TeamsSection />, admin)
  await openTeam()
  await userEvent.type(await screen.findByLabelText("E-mail"), "x@example.com{Enter}")
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(screen.getByLabelText("E-mail")).toHaveValue("x@example.com")
  view.unmount()

  api.listTeams.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<TeamsSection />, admin)
  expect(await screen.findByText(/os times/)).toBeTruthy()
})
