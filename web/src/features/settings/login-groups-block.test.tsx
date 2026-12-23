import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Access, LoginGroups, LoginProvider } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { LoginGroupsBlock } from "./login-groups-block"

const { api, toast } = vi.hoisted(() => ({
  api: { getLoginGroups: vi.fn(), setLoginGroups: vi.fn(), listTeams: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api, SSO_PROVIDER: "sso" }))
vi.mock("sonner", () => ({ toast }))

const provider = (id: string, name: string, kind: LoginProvider["kind"]): LoginProvider => ({
  id,
  name,
  kind,
  issuerUrl: "",
  clientId: "c",
  allowed: [],
  adminRole: "",
  enabled: true,
})
const access = (over: Partial<Access> = {}): Access => ({
  local: true,
  localRequired: false,
  sso: true,
  callbackUrl: "",
  providers: [provider("idp-g", "Google", "google"), provider("idp-a", "Acme", "oidc")],
  people: [],
  ...over,
})
let saved: Record<string, LoginGroups>

beforeEach(() => {
  vi.clearAllMocks()
  saved = {
    sso: { provider: "sso", claim: "groups", adminGroup: "", links: [{ group: "web", teamId: "t1", role: "member" }] },
    "idp-a": { provider: "idp-a", claim: "", adminGroup: "", links: [] },
  }
  api.getLoginGroups.mockImplementation(async (id: string) => saved[id])
  api.setLoginGroups.mockImplementation(async (id: string, g: object) => (saved[id] = { ...saved[id], ...g }))
  api.listTeams.mockResolvedValue([
    { id: "t1", name: "Web" },
    { id: "t2", name: "Dados" },
  ])
})

const choose = async (form: HTMLElement, field: string, option: string) => {
  await userEvent.click(within(form).getByRole("combobox", { name: field }))
  await userEvent.click(await screen.findByRole("option", { name: option }))
}

it("mostra o SSO e os provedores que informam grupos, e o que cada um tem", async () => {
  renderWithQuery(<LoginGroupsBlock access={access()} />)
  expect(await screen.findByText("SSO da instalação")).toBeInTheDocument()
  expect(screen.getByText(/1 ligação/)).toHaveTextContent("Campo groups · 1 ligação")
  expect(await screen.findByText("Desligado")).toBeInTheDocument()
  expect(screen.queryByText("Google")).toBeNull()
})

it("liga um grupo a um time e desfaz outro", async () => {
  renderWithQuery(<LoginGroupsBlock access={access()} />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar os grupos de SSO da instalação" }))
  const form = screen.getByRole("form", { name: "Grupos de SSO da instalação" })
  await userEvent.click(within(form).getByRole("button", { name: "Ligar grupo" }))
  const group = within(form).getByRole("textbox", { name: "Grupo no provedor da ligação 2" })
  expect(group).toHaveFocus()
  await userEvent.type(group, " dados ")
  const save = within(form).getByRole("button", { name: "Salvar" })
  expect(save).toBeDisabled() // falta o time
  await choose(form, "Time da ligação 2", "Dados")
  await choose(form, "Papel no time da ligação 2", "Maintainer")
  await userEvent.click(within(form).getByRole("button", { name: "Desfazer a ligação 1" }))
  expect(within(form).getByRole("button", { name: "Ligar grupo" })).toHaveFocus()
  await userEvent.click(save)
  expect(api.setLoginGroups).toHaveBeenCalledWith("sso", {
    claim: "groups",
    adminGroup: "",
    links: [{ group: "dados", teamId: "t2", role: "maintainer" }],
  })
  await waitFor(() => expect(screen.queryByRole("form")).toBeNull())
  expect(toast.success).toHaveBeenCalledWith("Grupos de SSO da instalação salvos")
})

it("dá administração por grupo só com a opção à parte e o campo preenchido", async () => {
  renderWithQuery(<LoginGroupsBlock access={access({ sso: false })} />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar os grupos de Acme" }))
  const option = screen.getByRole("switch", { name: "Um grupo dá acesso de administrador" })
  expect(option).not.toBeChecked()
  expect(screen.queryByLabelText("Grupo dos administradores")).toBeNull()
  await userEvent.click(option)
  await userEvent.type(screen.getByLabelText("Grupo dos administradores"), "chefia")
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
  await userEvent.type(screen.getByLabelText("Campo do token com os grupos"), "papeis")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  expect(await screen.findByText(/administradores:/)).toHaveTextContent("administradores: chefia")

  await userEvent.click(screen.getByRole("button", { name: "Editar os grupos de Acme" }))
  await userEvent.click(screen.getByRole("switch", { name: "Um grupo dá acesso de administrador" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  expect(api.setLoginGroups).toHaveBeenLastCalledWith("idp-a", { claim: "papeis", adminGroup: "", links: [] })
})

it("diz quando um login veio sem os grupos e quando as ligações estão paradas", async () => {
  saved.sso = { ...saved.sso, problem: "o token não trouxe o campo groups", problemAt: "2026-12-01T12:00:00Z" }
  saved["idp-a"].links = saved.sso.links
  renderWithQuery(<LoginGroupsBlock access={access()} />)
  expect(await screen.findByText(/Um login veio sem os grupos em/)).toHaveTextContent(
    /o token não trouxe o campo groups\. Ninguém saiu de time por isso/
  )
  expect(screen.getByText("Desligado, com 1 ligação à espera do nome do campo")).toBeInTheDocument()
})

it("explica o que falta sem provedor, sem time e na falha", async () => {
  const { unmount } = renderWithQuery(<LoginGroupsBlock access={access({ sso: false, providers: [] })} />)
  expect(screen.getByText(/Nenhum provedor daqui informa grupos/)).toBeInTheDocument()
  unmount()

  api.listTeams.mockResolvedValue([])
  api.getLoginGroups.mockRejectedValueOnce(new Error("sem rede"))
  renderWithQuery(<LoginGroupsBlock access={access({ providers: [] })} />)
  expect(await screen.findByRole("alert")).toHaveTextContent("os grupos de SSO da instalação: sem rede")
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  await userEvent.click(await screen.findByRole("button", { name: "Editar os grupos de SSO da instalação" }))
  expect(screen.getByText(/Crie um time antes/)).toBeInTheDocument()
  api.setLoginGroups.mockRejectedValueOnce(new Error("recusado"))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(screen.queryByRole("form")).toBeNull()
})
