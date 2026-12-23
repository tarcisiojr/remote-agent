import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Team } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { TeamVariables } from "./team-variables"

const { api, toast } = vi.hoisted(() => ({
  api: { listTeamVariables: vi.fn(), putTeamVariable: vi.fn(), deleteTeamVariable: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const team = (...can: string[]) =>
  ({ id: "web", name: "Web", members: 2, policy: {}, can: ["team:variables", ...can] }) as unknown as Team
const variable = (id: string, name: string, repo = "", savedBy?: string, hasValue = true) => ({
  id,
  name,
  repo,
  savedBy,
  hasValue,
})
const seen = (items: ReturnType<typeof variable>[], value = true, origin = "installation", limit = 50) =>
  api.listTeamVariables.mockResolvedValue({ items, limit, enabled: { value, origin } })

beforeEach(() => {
  vi.clearAllMocks()
  api.putTeamVariable.mockResolvedValue({})
  api.deleteTeamVariable.mockResolvedValue(undefined)
})

it("o membro vê só os nomes", async () => {
  seen([variable("v1", "NPM_TOKEN"), variable("v2", "SENTRY_DSN", "gitlab.example.com/acme/api")])
  renderWithQuery(<TeamVariables team={team()} />)
  const list = within(await screen.findByRole("list", { name: "Variáveis do time" }))
  expect(list.getByText("NPM_TOKEN")).toBeTruthy()
  expect(list.getByText("gitlab.example.com/acme/api")).toBeTruthy()
  expect(screen.queryByRole("button")).toBeNull()
  expect(screen.getByText(/consegue lê-lo na sandbox/)).toBeTruthy()
})

it("quem cuida guarda uma num repositório, e o foco volta ao botão", async () => {
  seen([])
  renderWithQuery(<TeamVariables team={team("team:variables_manage")} />)
  await userEvent.click(await screen.findByRole("button", { name: "Guardar variável do time" }))
  expect(document.activeElement).toBe(screen.getByLabelText("Nome"))
  await userEvent.type(screen.getByLabelText("Nome"), "npm_token")
  await userEvent.type(screen.getByLabelText("Valor"), "segredo")
  await userEvent.type(screen.getByLabelText(/Repositório/), " gitlab.example.com/acme/api {Enter}")
  await waitFor(() =>
    expect(api.putTeamVariable).toHaveBeenCalledWith("web", {
      name: "NPM_TOKEN",
      value: "segredo",
      repo: "gitlab.example.com/acme/api",
    })
  )
  const button = await screen.findByRole("button", { name: "Guardar variável do time" })
  expect(document.activeElement).toBe(button)
  expect(toast.success).toHaveBeenCalledWith("NPM_TOKEN salva")

  await userEvent.click(button)
  await userEvent.keyboard("{Escape}")
  expect(screen.queryByLabelText("Nome")).toBeNull()
})

it("quem cuida troca o valor e remove a do repositório certo", async () => {
  seen([variable("v1", "TOKEN", "", "Bia"), variable("v2", "TOKEN", "gitlab.example.com/acme/api", "Bia")])
  renderWithQuery(<TeamVariables team={team("team:variables_manage")} />)
  expect(await screen.findAllByText(/valor salvo por Bia/)).toHaveLength(2)
  await userEvent.click(screen.getByRole("button", { name: "Editar TOKEN em gitlab.example.com/acme/api" }))
  await userEvent.type(screen.getByLabelText(/Novo valor de/), "outro{Enter}")
  await waitFor(() =>
    expect(api.putTeamVariable).toHaveBeenCalledWith("web", {
      name: "TOKEN",
      value: "outro",
      repo: "gitlab.example.com/acme/api",
    })
  )
  await userEvent.click(screen.getByRole("button", { name: "Remover TOKEN" }))
  const dialog = within(await screen.findByRole("alertdialog"))
  expect(dialog.getByText(/troque-o também no serviço/)).toBeTruthy()
  await userEvent.click(dialog.getByRole("button", { name: "Remover" }))
  await waitFor(() => expect(api.deleteTeamVariable).toHaveBeenCalledWith("web", "v1"))
})

it("a que ficou sem valor pede para salvar de novo, e o membro só fica sabendo", async () => {
  seen([variable("v1", "TOKEN", "", "Bia", false)])
  const { unmount } = renderWithQuery(<TeamVariables team={team("team:variables_manage")} />)
  expect(await screen.findByText(/Sem valor: salve de novo/)).toBeTruthy()
  expect(screen.queryByText(/valor salvo por/)).toBeNull()
  unmount()
  renderWithQuery(<TeamVariables team={team()} />)
  expect(await screen.findByText("Sem valor: nenhuma sandbox a recebe.")).toBeTruthy()
})

it("ao trocar, diz que as sessões abertas ficam com o anterior", async () => {
  seen([variable("v1", "TOKEN")])
  renderWithQuery(<TeamVariables team={team("team:variables_manage")} />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar TOKEN" }))
  await userEvent.type(screen.getByLabelText(/Novo valor de/), "outro{Enter}")
  await waitFor(() => expect(toast.success).toHaveBeenCalled())
  expect(toast.success.mock.calls[0][1].description).toMatch(/as abertas continuam com o anterior.*troque-o também/)
})

it("avisa do nome que a plataforma já define", async () => {
  seen([])
  renderWithQuery(<TeamVariables team={team("team:variables_manage")} />)
  await userEvent.click(await screen.findByRole("button", { name: "Guardar variável do time" }))
  await userEvent.type(screen.getByLabelText("Nome"), "node_extra_ca_certs")
  expect(screen.getByText(/ela define este nome nas sandboxes/)).toBeTruthy()
})

it("desligadas, diz quem desligou e só deixa remover", async () => {
  seen([variable("v1", "TOKEN")], false, "organization")
  renderWithQuery(<TeamVariables team={team("team:variables_manage")} />)
  expect(await screen.findByText(/Desligadas nas regras da organização/)).toBeTruthy()
  expect(screen.getByRole("button", { name: "Remover TOKEN" })).toBeTruthy()
  expect(screen.queryByRole("button", { name: /Editar|Guardar/ })).toBeNull()
})

it("no limite, explica o botão apagado; sem a lista, mostra o erro", async () => {
  seen([variable("v1", "TOKEN")], true, "installation", 1)
  const { unmount } = renderWithQuery(<TeamVariables team={team("team:variables_manage")} />)
  const add = (await screen.findByRole("button", { name: "Guardar variável do time" })) as HTMLButtonElement
  expect(add.disabled).toBe(true)
  expect(screen.getByText(/São até 1/)).toBeTruthy()
  unmount()

  api.listTeamVariables.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<TeamVariables team={team()} />)
  expect(await screen.findByText(/as variáveis do time/)).toBeTruthy()
})

it("a recusa mantém o que foi digitado", async () => {
  seen([])
  api.putTeamVariable.mockRejectedValue(new Error("nome recusado"))
  renderWithQuery(<TeamVariables team={team("team:variables_manage")} />)
  await userEvent.click(await screen.findByRole("button", { name: "Guardar variável do time" }))
  await userEvent.type(screen.getByLabelText("Nome"), "NODE_OPTIONS")
  await userEvent.type(screen.getByLabelText("Valor"), "x{Enter}")
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect((screen.getByLabelText("Nome") as HTMLInputElement).value).toBe("NODE_OPTIONS")
})
