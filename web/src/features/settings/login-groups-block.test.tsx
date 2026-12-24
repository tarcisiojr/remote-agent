import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type Access, type LoginGroups, type LoginProvider } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { LoginGroupsBlock } from "./login-groups-block"

const { api, toast } = vi.hoisted(() => ({
  api: { getLoginGroups: vi.fn(), setLoginGroups: vi.fn(), listTeams: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", async (original) => ({
  api,
  SSO_PROVIDER: "sso",
  ApiError: (await original<typeof import("@/lib/api")>()).ApiError,
}))
vi.mock("sonner", () => ({ toast }))

const provider = (id: string, name: string, kind: LoginProvider["kind"]): LoginProvider => ({
  id,
  name,
  kind,
  issuerUrl: "",
  clientId: "c",
  allowed: [],
  adminRole: "",
  requireAcr: [],
  requireAmr: [],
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
    sso: {
      provider: "sso",
      revision: "r1",
      source: "login",
      scim: false,
      received: [],
      claim: "groups",
      adminGroup: "",
      links: [{ group: "web", teamId: "t1", role: "member" }],
    },
    "idp-a": {
      provider: "idp-a",
      revision: "r1",
      source: "login",
      scim: false,
      received: [],
      claim: "",
      adminGroup: "",
      links: [],
    },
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
  expect(screen.getByText(/1 ligação/)).toHaveTextContent("Vêm do login, no campo groups · 1 ligação")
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
    source: "login",
    claim: "groups",
    adminGroup: "",
    links: [{ group: "dados", teamId: "t2", role: "maintainer" }],
    revision: "r1",
  })
  await waitFor(() => expect(screen.queryByRole("form")).toBeNull())
  expect(toast.success).toHaveBeenCalledWith("Grupos de SSO da instalação salvos")
})

it.each([
  ["absent", /não tem mais este login/],
  ["moved", /endereço do provedor mudou.*Confira as ligações e salve/],
  ["disabled", /provedor está desligado/],
] as const)("diz por que os grupos estão parados: %s", async (stopped, text) => {
  saved.sso.stopped = stopped
  saved["idp-a"].stopped = stopped // sem regras, não há o que dizer
  renderWithQuery(<LoginGroupsBlock access={access({ sso: stopped !== "absent" })} />)
  expect(await screen.findByText("SSO da instalação")).toBeInTheDocument()
  expect(await screen.findAllByText(text)).toHaveLength(1)
})

it("esquece o SSO que a instalação não tem mais só quando ele não tem regras", async () => {
  saved.sso = { ...saved.sso, claim: "", links: [] }
  renderWithQuery(<LoginGroupsBlock access={access({ sso: false })} />)
  expect(await screen.findByText("Desligado")).toBeInTheDocument()
  expect(screen.queryByText("SSO da instalação")).toBeNull()
})

it("não grava por cima de quem mudou as regras antes", async () => {
  renderWithQuery(<LoginGroupsBlock access={access({ providers: [] })} />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar os grupos de SSO da instalação" }))
  api.setLoginGroups.mockRejectedValueOnce(new ApiError(409, "conflict", "as regras mudaram"))
  saved.sso = { ...saved.sso, revision: "r2", links: [] }
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  expect(await screen.findByText(/nenhum grupo ligado/)).toBeInTheDocument()
  expect(toast.error).toHaveBeenCalled()
  expect(screen.queryByRole("form")).toBeNull()
})

it("dá administração por grupo só com a opção à parte e o campo preenchido", async () => {
  renderWithQuery(<LoginGroupsBlock access={access({ sso: false })} />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar os grupos de Acme" }))
  const option = screen.getByRole("switch", { name: "Um grupo dá acesso de administrador" })
  expect(option).not.toBeChecked()
  expect(
    screen.getByText(/Quem não está vira desenvolvedor .* também auditores e administradores escolhidos à mão/)
  ).toBeInTheDocument()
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
  expect(api.setLoginGroups).toHaveBeenLastCalledWith("idp-a", {
    source: "login",
    claim: "papeis",
    adminGroup: "",
    links: [],
    revision: "r1",
  })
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

/** O SSO com grupos do SCIM: um certo, um renomeado, um apagado e um que ninguém escolheu. */
const fromSCIM = (over: Partial<LoginGroups> = {}): LoginGroups => ({
  ...saved.sso,
  source: "scim",
  scim: true,
  links: [
    { group: "Web", groupId: "g1", teamId: "t1", role: "member" },
    { group: "Dados", groupId: "g2", teamId: "t2", role: "member" },
    { group: "Velho", groupId: "g0", teamId: "t2", role: "member" },
    { group: "Do token", teamId: "t1", role: "member" },
  ],
  received: [
    {
      id: "g1",
      name: "Web",
      members: 9,
      pending: { unknown: 1, conflict: 2, off: 1, waiting: 7 },
      issues: [
        { state: "unknown", name: "x-1" },
        { state: "waiting", name: "Elisa" },
      ],
    },
    { id: "g2", name: "Toda a empresa", members: 1, pending: {}, issues: [] },
    { id: "g3", name: "Novo", members: 0, pending: { unknown: 2, off: 2 }, issues: [] },
  ],
  ...over,
})
const edit = async () => {
  await userEvent.click(await screen.findByRole("button", { name: "Editar os grupos de SSO da instalação" }))
  return screen.getByRole("form", { name: "Grupos de SSO da instalação" })
}

it("mostra os grupos recebidos, a que time vão e quem não entra", async () => {
  saved.sso = fromSCIM()
  renderWithQuery(<LoginGroupsBlock access={access({ providers: [] })} />)
  expect(await screen.findByText(/Vêm do SCIM e valem na hora/)).toHaveTextContent("4 ligações")
  expect(screen.getByText(/3 ligações esperam você conferir/)).toBeInTheDocument()
  const rows = screen.getAllByRole("listitem", { hidden: true }).slice(1)
  expect(rows[0]).toHaveTextContent("Web · 9 membros · ligado a Web")
  expect(rows[0]).toHaveTextContent("1 não é uma pessoa que este provedor mandou, e não entra no time (x-1).")
  expect(rows[0]).toHaveTextContent("2 com mais de uma conta: resolva em Contas pelo provedor.")
  expect(rows[0]).toHaveTextContent("7 ainda sem conta: entra no time no primeiro login (Elisa e mais 6).")
  expect(rows[1]).toHaveTextContent("Toda a empresa · 1 membro · ligado a Dados")
  expect(rows[2]).toHaveTextContent("Novo · 0 membros · sem ligação")
  expect(rows[2]).toHaveTextContent("2 não são pessoas")
  expect(rows[2]).toHaveTextContent("2 desligadas.")
})

it("diz qual ligação conferir, e só escolher de novo a refaz", async () => {
  saved.sso = fromSCIM({ adminGroup: "Chefia", adminGroupId: "g9" })
  renderWithQuery(<LoginGroupsBlock access={access({ providers: [] })} />)
  expect(await screen.findByText(/4 ligações esperam/)).toBeInTheDocument()
  const form = await edit()
  const group = (n: number) => within(form).getByRole("combobox", { name: `Grupo no provedor da ligação ${n}` })
  expect(group(1)).toHaveTextContent("Web")
  expect(group(2)).toHaveTextContent("Dados (confira)")
  expect(group(2)).toHaveAccessibleDescription(/ele agora se chama Toda a empresa\. Escolha o grupo certo/)
  expect(group(3)).toHaveTextContent("Velho (confira)")
  expect(group(3)).toHaveAccessibleDescription(/o provedor apagou este grupo/)
  expect(group(4)).toHaveTextContent("Do token (confira)")
  expect(group(4)).toHaveAccessibleDescription(/ninguém escolheu ainda/)
  expect(within(form).getByRole("combobox", { name: "Grupo dos administradores" })).toHaveTextContent(
    "Chefia (confira)"
  )
  await choose(form, "Grupo no provedor da ligação 2", "Toda a empresa")
  await choose(form, "Grupo dos administradores", "Novo")
  await userEvent.click(within(form).getByRole("button", { name: "Desfazer a ligação 3" }))
  await userEvent.click(within(form).getByRole("button", { name: "Salvar" }))
  expect(api.setLoginGroups).toHaveBeenCalledWith("sso", {
    source: "scim",
    claim: "groups",
    adminGroup: "Novo",
    adminGroupId: "g3",
    links: [
      { group: "Web", groupId: "g1", teamId: "t1", role: "member" },
      { group: "Toda a empresa", groupId: "g2", teamId: "t2", role: "member" },
      { group: "Do token", groupId: undefined, teamId: "t1", role: "member" },
    ],
    revision: "r1",
  })
  expect(await screen.findByText(/1 ligação espera você conferir/)).toBeInTheDocument()
})

it("troca a origem dos grupos, do login para o SCIM", async () => {
  saved.sso = { ...fromSCIM(), source: "login", links: [] }
  renderWithQuery(<LoginGroupsBlock access={access({ providers: [] })} />)
  expect(await screen.findByText(/também manda grupos por SCIM/)).toBeInTheDocument()
  const form = await edit()
  expect(within(form).getByText(/Valem no próximo login de cada pessoa/)).toBeInTheDocument()
  await choose(form, "De onde vêm os grupos", "Do provedor, por SCIM")
  expect(within(form).queryByLabelText("Campo do token com os grupos")).toBeNull()
  expect(within(form).getByText(/ganha ou perde o time na hora/)).toBeInTheDocument()
  await userEvent.click(within(form).getByRole("switch", { name: "Um grupo dá acesso de administrador" }))
  expect(within(form).getByRole("button", { name: "Salvar" })).toBeDisabled() // falta o grupo
  await userEvent.click(within(form).getByRole("switch", { name: "Um grupo dá acesso de administrador" }))
  await userEvent.click(within(form).getByRole("button", { name: "Ligar grupo" }))
  expect(within(form).getByRole("combobox", { name: "Grupo no provedor da ligação 1" })).toHaveFocus()
  await choose(form, "Grupo no provedor da ligação 1", "Novo")
  await choose(form, "Time da ligação 1", "Dados")
  await userEvent.click(within(form).getByRole("button", { name: "Salvar" }))
  expect(api.setLoginGroups.mock.lastCall![1]).toMatchObject({
    source: "scim",
    links: [{ group: "Novo", groupId: "g3", teamId: "t2", role: "member" }],
  })
})

it("sem grupos recebidos ou com o SCIM desligado, diz o que fazer", async () => {
  saved.sso = fromSCIM({ received: [], links: [] })
  const { unmount } = renderWithQuery(<LoginGroupsBlock access={access({ providers: [] })} />)
  expect(await screen.findByText(/ainda não mandou nenhum grupo\. Inclua-os/)).toBeInTheDocument()
  expect(within(await edit()).getByText(/Salve assim, e ligue-os quando chegarem/)).toBeInTheDocument()
  unmount()

  saved.sso = fromSCIM({ scim: false, stopped: "scim_off" })
  renderWithQuery(<LoginGroupsBlock access={access({ providers: [] })} />)
  expect(await screen.findByText(/SCIM deste provedor está desligado, e os grupos pararam/)).toBeInTheDocument()
  expect(screen.queryByText(/esperam você conferir/)).toBeNull()
  const form = await edit()
  await userEvent.click(within(form).getByRole("combobox", { name: "De onde vêm os grupos" }))
  expect(await screen.findByRole("option", { name: /por SCIM \(desligado\)/ })).toHaveAttribute("aria-disabled", "true")
})
