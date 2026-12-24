import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Access, Person } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { rowAction } from "@/test/row-menu"
import { AccessSection } from "./access-section"
import { parseAllowed } from "./login-providers-block"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getAccess: vi.fn(),
    listCodeApps: vi.fn(),
    setLocalLogin: vi.fn(),
    saveLoginProvider: vi.fn(),
    deleteLoginProvider: vi.fn(),
    setPersonAccess: vi.fn(),
    resetPersonPassword: vi.fn(),
    endPersonLogins: vi.fn(),
    resetPersonSecondFactor: vi.fn(),
    getOrganization: vi.fn(),
    createPerson: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("./login-groups-block", () => ({ LoginGroupsBlock: () => null }))
vi.mock("./directory-block", () => ({ DirectoryBlock: () => null }))
vi.mock("./api-tokens-block", () => ({ ApiTokensBlock: () => null }))
vi.mock("sonner", () => ({ toast }))
vi.mock("@/features/auth/auth-gate", () => ({ useMe: () => ({ id: "u-admin" }) }))

const person = (p: Partial<Person>): Person => ({
  id: "u-x",
  name: "Pessoa",
  email: "x@empresa.com",
  role: "dev",
  origin: "local",
  roleFixed: false,
  disabled: false,
  secondFactor: false,
  createdAt: "2026-12-01T00:00:00Z",
  ...p,
})

const google = {
  id: "lp-1",
  name: "Google",
  kind: "google" as const,
  issuerUrl: "",
  clientId: "cid",
  allowed: ["empresa.com"],
  adminRole: "",
  requireAcr: [],
  requireAmr: [],
  enabled: true,
}

const access = (over: Partial<Access> = {}): Access => ({
  local: true,
  localRequired: false,
  sso: true,
  callbackUrl: "https://agents/api/auth/callback",
  providers: [google],
  people: [
    person({ id: "u-admin", name: "Admin", email: "admin@empresa.com", role: "admin" }),
    person({ id: "u-ana", name: "Ana", email: "ana@empresa.com" }),
    person({ id: "u-bia", name: "Bia", email: "bia@empresa.com", origin: "lp-1", disabled: true }),
    person({ id: "u-caio", name: "Caio", email: "caio@empresa.com", origin: "sso", roleFixed: true }),
    person({ id: "u-dani", name: "Dani", email: "dani@empresa.com", origin: "lp-velho" }),
  ],
  ...over,
})

const demand = (secondFactor: string) =>
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: { login: { secondFactor } }, limits: {} })

beforeEach(() => {
  vi.clearAllMocks()
  api.getAccess.mockResolvedValue(access())
  demand("optional")
  api.listCodeApps.mockResolvedValue({ items: [], callbackUrl: "https://agents/api/auth/connection" })
  for (const fn of [api.setLocalLogin, api.deleteLoginProvider, api.setPersonAccess]) fn.mockResolvedValue(undefined)
  api.saveLoginProvider.mockImplementation(async (_id: string | null, req: { name: string }) => ({ ...google, ...req }))
  api.resetPersonPassword.mockResolvedValue({ password: "nova-senha-123" })
  api.createPerson.mockResolvedValue({ person: person({ email: "eva@empresa.com" }), password: "inicial-456" })
})

async function confirm(button: string, action: string) {
  await userEvent.click(screen.getByRole("button", { name: button }))
  await answer(action)
}

async function answer(action: string) {
  const dialog = await screen.findByRole("alertdialog")
  await userEvent.click(within(dialog).getByRole("button", { name: action }))
  // Enquanto o diálogo fecha, o resto da página fica escondido dos leitores de tela.
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
}

it("separa domínios e e-mails", () => {
  expect(parseAllowed("a.com, b@c.com\n d.com;;")).toEqual(["a.com", "b@c.com", "d.com"])
})

it("mostra as pessoas, a origem de cada uma e desliga o login com senha", async () => {
  renderWithQuery(<AccessSection />)
  expect(await screen.findByText(/SSO definido na instalação/)).toBeTruthy()
  expect(screen.getByText("ana@empresa.com · senha")).toBeTruthy()
  expect(screen.getByText("bia@empresa.com · Google")).toBeTruthy()
  expect(screen.getByText("caio@empresa.com · SSO")).toBeTruthy()
  expect(screen.getByText("dani@empresa.com · provedor removido")).toBeTruthy()
  expect(screen.getByText("bloqueada")).toBeTruthy()
  expect(screen.getByText("você")).toBeTruthy()
  await userEvent.click(screen.getByRole("switch", { name: "E-mail e senha" }))
  await waitFor(() => expect(api.setLocalLogin).toHaveBeenCalledWith(false))
})

it("avisa quando o login com senha é obrigatório ou está desligado", async () => {
  api.getAccess.mockResolvedValue(access({ localRequired: true, sso: false }))
  const view = renderWithQuery(<AccessSection />)
  expect(await screen.findByText(/não pode ser desligado/)).toBeTruthy()
  view.unmount()
  api.getAccess.mockResolvedValue(access({ local: false }))
  renderWithQuery(<AccessSection />)
  expect(await screen.findByText("ana@empresa.com · senha (login desligado)")).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Nova conta" })).toBeNull()
})

it("quem o provedor bloqueou só é liberado por ele, enquanto o SCIM a gere", async () => {
  const blocked = { origin: "sso", disabled: true, blockedByProvider: true }
  api.getAccess.mockResolvedValue(
    access({
      people: [
        person({ id: "u-eva", name: "Eva", email: "eva@empresa.com", managed: true, ...blocked }),
        person({ id: "u-ivo", name: "Ivo", email: "ivo@empresa.com", ...blocked }),
      ],
    })
  )
  renderWithQuery(<AccessSection />)
  expect(await screen.findByText("eva@empresa.com · SSO, bloqueada por SCIM")).toBeInTheDocument()
  expect(screen.getByText("ivo@empresa.com · SSO, bloqueada por SCIM")).toBeInTheDocument()
  expect(screen.getByText("Reative no provedor")).toBeInTheDocument()
  // O SCIM saiu, e a administração desfaz o que ele deixou.
  await userEvent.click(screen.getByRole("button", { name: "Liberar" }))
  await waitFor(() => expect(api.setPersonAccess).toHaveBeenCalledWith("u-ivo", { role: "dev", disabled: false }))
})

it("bloqueia, libera e gera senha nova", async () => {
  renderWithQuery(<AccessSection />)
  await screen.findByText("Ana")
  await confirm("Bloquear Ana", "Bloquear")
  await waitFor(() => expect(api.setPersonAccess).toHaveBeenCalledWith("u-ana", { role: "dev", disabled: true }))
  await userEvent.click(await screen.findByRole("button", { name: "Liberar" }))
  await waitFor(() => expect(api.setPersonAccess).toHaveBeenCalledWith("u-bia", { role: "dev", disabled: false }))
  await confirm("Gerar nova senha para Ana", "Gerar senha")
  expect(await screen.findByText("Senha inicial de ana@empresa.com")).toBeTruthy()
  expect(screen.getByText("nova-senha-123")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Já copiei" }))
  expect(screen.queryByText("nova-senha-123")).toBeNull()
})

it("muda o papel de uma pessoa", async () => {
  renderWithQuery(<AccessSection />)
  await userEvent.click(await screen.findByRole("combobox", { name: "Papel de Ana" }))
  await userEvent.click(await screen.findByRole("option", { name: "Administrador" }))
  await waitFor(() => expect(api.setPersonAccess).toHaveBeenCalledWith("u-ana", { role: "admin", disabled: false }))
})

it("cria uma conta e mostra a senha inicial", async () => {
  renderWithQuery(<AccessSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Nova conta" }))
  const create = screen.getByRole("button", { name: "Criar conta" }) as HTMLButtonElement
  await userEvent.type(screen.getByLabelText("Nome"), "Eva")
  await userEvent.type(screen.getByLabelText("E-mail"), "eva")
  expect(create.disabled).toBe(true)
  await userEvent.type(screen.getByLabelText("E-mail"), "@empresa.com{Enter}")
  await waitFor(() =>
    expect(api.createPerson).toHaveBeenCalledWith({ name: "Eva", email: "eva@empresa.com", role: "dev" })
  )
  expect(await screen.findByText("inicial-456")).toBeTruthy()

  await userEvent.click(screen.getByRole("button", { name: "Nova conta" }))
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(screen.queryByLabelText("E-mail")).toBeNull()
})

it("liga, edita e remove um provedor", async () => {
  renderWithQuery(<AccessSection />)
  await userEvent.click(await screen.findByLabelText("Aceitar login com Google"))
  await waitFor(() =>
    expect(api.saveLoginProvider).toHaveBeenCalledWith("lp-1", expect.objectContaining({ enabled: false }))
  )

  await userEvent.click(screen.getByRole("button", { name: "Editar Google" }))
  expect(screen.getByPlaceholderText("Deixe vazio para manter o atual")).toBeTruthy()
  const allowed = screen.getByLabelText("Quem pode entrar")
  await userEvent.clear(allowed)
  await userEvent.type(allowed, "empresa.com, parceiro.com")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.saveLoginProvider).toHaveBeenLastCalledWith(
      "lp-1",
      expect.objectContaining({ allowed: ["empresa.com", "parceiro.com"], clientSecret: "", issuerUrl: "" })
    )
  )
  expect(toast.success).toHaveBeenCalledWith("Google salvo")

  await rowAction("Google", "Remover")
  await answer("Remover")
  await waitFor(() => expect(api.deleteLoginProvider).toHaveBeenCalledWith("lp-1"))
})

it("cadastra um provedor OpenID Connect", async () => {
  api.getAccess.mockResolvedValue(access({ providers: [] }))
  renderWithQuery(<AccessSection />)
  expect(await screen.findByText(/Nenhum provedor cadastrado/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Adicionar provedor" }))
  expect(screen.getByText(/No Google Cloud/)).toBeTruthy()
  await userEvent.click(screen.getByRole("combobox", { name: "Serviço" }))
  await userEvent.click(await screen.findByRole("option", { name: "Outro (OpenID Connect)" }))
  await userEvent.type(screen.getByLabelText("Nome no botão de login"), "Microsoft")
  await userEvent.type(screen.getByLabelText("Endereço do provedor (issuer)"), "https://login.empresa.com")
  await userEvent.type(screen.getByLabelText("Client ID"), "abc")
  await userEvent.type(screen.getByLabelText("Client secret"), "s3cr3t")
  await userEvent.type(screen.getByLabelText(/Papel que vira administrador/), "admins")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.saveLoginProvider).toHaveBeenCalledWith(null, {
      name: "Microsoft",
      kind: "oidc",
      issuerUrl: "https://login.empresa.com",
      clientId: "abc",
      clientSecret: "s3cr3t",
      allowed: [],
      adminRole: "admins",
      requireAcr: [],
      requireAmr: [],
      enabled: true,
    })
  )
})

it("avisa os erros", async () => {
  api.setLocalLogin.mockRejectedValue(new Error("falhou"))
  api.resetPersonPassword.mockRejectedValue(new Error("falhou"))
  api.deleteLoginProvider.mockRejectedValue(new Error("falhou"))
  renderWithQuery(<AccessSection />)
  await userEvent.click(await screen.findByRole("switch", { name: "E-mail e senha" }))
  await confirm("Gerar nova senha para Ana", "Gerar senha")
  await rowAction("Google", "Remover")
  await answer("Remover")
  await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(3))
})

it("avisa quando não consegue ler os acessos", async () => {
  api.getAccess.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<AccessSection />)
  expect(await screen.findByText(/os acessos/)).toBeTruthy()
})

it("duplica um provedor sem o client secret, desligado", async () => {
  renderWithQuery(<AccessSection />)
  await screen.findByText("Ana")
  await rowAction("Google", "Duplicar")
  const form = within(screen.getByRole("form", { name: "Duplicar provedor" }))
  expect(form.getByLabelText("Nome no botão de login")).toHaveFocus()
  expect(form.getByLabelText("Client secret")).toHaveValue("")
  expect(form.getByRole("button", { name: "Salvar" })).toBeDisabled()
  await userEvent.type(form.getByLabelText("Client secret"), "outro")
  await userEvent.click(form.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.saveLoginProvider).toHaveBeenCalledWith(
      null,
      expect.objectContaining({ name: "Google (cópia)", clientSecret: "outro", enabled: false })
    )
  )
  expect(await screen.findByRole("button", { name: "Mais ações de Google" })).toHaveFocus()
})

it.each([
  [0, "Ana não estava em nenhum navegador"],
  [1, "Ana saiu de 1 navegador"],
  [3, "Ana saiu de 3 navegadores"],
])("encerra os logins de alguém e diz de quantos (%s)", async (ended, text) => {
  api.endPersonLogins.mockResolvedValue({ ended })
  renderWithQuery(<AccessSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Encerrar os logins de Ana" }))
  expect(api.endPersonLogins).not.toHaveBeenCalled()
  await userEvent.click(await screen.findByRole("button", { name: "Encerrar logins" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith(text))
  expect(api.endPersonLogins).toHaveBeenCalledWith("u-ana")
  // Nem os próprios, que têm a tela deles, nem os de quem já não entra.
  expect(screen.queryByRole("button", { name: "Encerrar os logins de Admin" })).toBeNull()
  expect(screen.queryByRole("button", { name: "Encerrar os logins de Bia" })).toBeNull()
})

it("zera o segundo fator de quem perdeu o celular, e não o próprio", async () => {
  api.getAccess.mockResolvedValue(
    access({
      people: [
        person({ id: "u-admin", name: "Admin", email: "admin@example.com", secondFactor: true }),
        person({ id: "u-ana", name: "Ana", email: "ana@example.com", secondFactor: true }),
        person({ id: "u-bia", name: "Bia", email: "bia@example.com" }),
      ],
    })
  )
  api.resetPersonSecondFactor.mockResolvedValue(undefined)
  renderWithQuery(<AccessSection />)
  expect(await screen.findByText("ana@example.com · senha e segundo fator")).toBeTruthy()
  expect(screen.getAllByRole("button", { name: /Zerar o segundo fator/ })).toHaveLength(1)
  await confirm("Zerar o segundo fator de Ana", "Zerar segundo fator")
  await waitFor(() => expect(api.resetPersonSecondFactor).toHaveBeenCalledWith("u-ana"))
  expect(toast.success).toHaveBeenCalledWith("O segundo fator de Ana foi zerado")
})

it.each([
  ["optional", /Depois, ela entra só com a senha/],
  ["admins", /Depois, ela entra só com a senha/],
  ["everyone", /ela liga outro ao entrar e, até lá, os tokens de API e a conversa pelo chat dela não funcionam/],
])("zerar com a regra %s diz como a pessoa entra depois", async (rule, text) => {
  demand(rule)
  api.getAccess.mockResolvedValue(
    access({ people: [person({ id: "u-ana", name: "Ana", email: "ana@example.com", secondFactor: true })] })
  )
  renderWithQuery(<AccessSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Zerar o segundo fator de Ana" }))
  expect(await screen.findByText(text)).toBeTruthy()
})

const promote = async (name: string) => {
  await userEvent.click(await screen.findByRole("combobox", { name: `Papel de ${name}` }))
  await userEvent.click(await screen.findByRole("option", { name: "Administrador" }))
}

it("promover quem não tem o segundo fator exigido diz o que para, antes de mudar", async () => {
  demand("admins")
  renderWithQuery(<AccessSection />)
  await screen.findByText("ana@empresa.com · senha")
  await waitFor(() => expect(api.getOrganization).toHaveBeenCalled())
  await promote("Ana")
  expect(
    await screen.findByText(
      /Ela sai na hora de todos os navegadores.*os tokens de API e a conversa pelo chat dela não funcionam/
    )
  ).toBeTruthy()
  expect(api.setPersonAccess).not.toHaveBeenCalled()
  await answer("Tornar administrador")
  await waitFor(() => expect(api.setPersonAccess).toHaveBeenCalledWith("u-ana", { role: "admin", disabled: false }))
})

it("promover quem entra por um provedor não pergunta: o segundo fator é de lá", async () => {
  demand("admins")
  renderWithQuery(<AccessSection />)
  await screen.findByText("dani@empresa.com · provedor removido")
  await promote("Dani")
  await waitFor(() => expect(api.setPersonAccess).toHaveBeenCalledWith("u-dani", { role: "admin", disabled: false }))
})

it("exige o segundo fator do provedor", async () => {
  api.getAccess.mockResolvedValue(
    access({ providers: [{ ...google, name: "Acme", kind: "oidc", issuerUrl: "https://id.example.com" }] })
  )
  renderWithQuery(<AccessSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar Acme" }))
  await userEvent.type(screen.getByLabelText("Níveis aceitos (acr)"), "phr phrh")
  await userEvent.type(screen.getByLabelText("Métodos aceitos (amr)"), "mfa")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.saveLoginProvider).toHaveBeenCalledWith(
      "lp-1",
      expect.objectContaining({ requireAcr: ["phr", "phrh"], requireAmr: ["mfa"] })
    )
  )
})
