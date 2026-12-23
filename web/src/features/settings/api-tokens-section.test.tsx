import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { ApiToken } from "@/lib/api"
import { ADMIN_CAN, renderWithQuery } from "@/test/render"
import { ApiTokensBlock } from "./api-tokens-block"
import { ApiTokensSection } from "./api-tokens-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getApiTokenPolicy: vi.fn(),
    setApiTokenPolicy: vi.fn(),
    listApiTokens: vi.fn(),
    listAllApiTokens: vi.fn(),
    createApiToken: vi.fn(),
    revokeApiToken: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const token = (t: Partial<ApiToken> = {}): ApiToken => ({
  id: "tok-1",
  ownerId: "ana",
  owner: "Ana",
  ownerEmail: "ana@example.com",
  name: "CI",
  scopes: ["sandboxes:write"],
  hint: "ab12",
  createdAt: "2026-12-01T00:00:00Z",
  expiresAt: new Date(Date.now() + 30 * 86_400_000).toISOString(),
  expired: false,
  needsLogin: false,
  ...t,
})

beforeEach(() => {
  vi.clearAllMocks()
  api.getApiTokenPolicy.mockResolvedValue({ enabled: true, maxDays: 90, loginDays: 30 })
  api.listApiTokens.mockResolvedValue([])
  api.listAllApiTokens.mockResolvedValue([])
  api.setApiTokenPolicy.mockResolvedValue(undefined)
  api.revokeApiToken.mockResolvedValue(undefined)
})

async function choose(label: string, option: string) {
  await userEvent.click(screen.getByRole("combobox", { name: label }))
  await userEvent.click(await screen.findByRole("option", { name: option }))
}

it("cria um token só depois de escolher o que ele pode, e mostra o valor uma vez", async () => {
  api.createApiToken.mockResolvedValue({ ...token(), secret: "rat_segredo" })
  renderWithQuery(<ApiTokensSection />)
  expect(await screen.findByText(/Nenhum token/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Novo token" }))
  await userEvent.type(screen.getByLabelText("Nome"), " CI ")
  const submit = screen.getByRole("button", { name: "Criar token" }) as HTMLButtonElement
  expect(submit.disabled).toBe(true)
  await choose("Sandboxes", "Ver e alterar")
  await choose("Validade", "7 dias")
  await userEvent.click(submit)
  await waitFor(() =>
    expect(api.createApiToken).toHaveBeenCalledWith({ name: "CI", scopes: ["sandboxes:write"], expiresInDays: 7 })
  )
  expect(await screen.findByText("rat_segredo")).toBeTruthy()
  expect(document.activeElement).toBe(screen.getByRole("alert"))
  await userEvent.click(screen.getByRole("button", { name: "Já copiei" }))
  expect(screen.queryByText("rat_segredo")).toBeNull()
})

it("continua no formulário quando a plataforma recusa", async () => {
  api.createApiToken.mockRejectedValue(new Error("você já tem um token com esse nome"))
  renderWithQuery(<ApiTokensSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Novo token" }))
  await userEvent.type(screen.getByLabelText("Nome"), "CI")
  await choose("Tarefas", "Ver")
  await userEvent.click(screen.getByRole("button", { name: "Criar token" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect((screen.getByLabelText("Nome") as HTMLInputElement).value).toBe("CI")
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(screen.getByRole("button", { name: "Novo token" })).toBeTruthy()
})

it("marca os vencidos e os que vão vencer, e revoga depois de confirmar", async () => {
  api.listApiTokens.mockResolvedValue([
    token(),
    token({ id: "tok-2", name: "Painel", expiresAt: new Date(Date.now() + 2.5 * 86_400_000).toISOString() }),
    token({ id: "tok-3", name: "Velho", expired: true }),
  ])
  renderWithQuery(<ApiTokensSection />)
  expect(await screen.findByText("vencido")).toBeTruthy()
  expect(screen.getByText("vence em 2 dias")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Revogar CI" }))
  expect(api.revokeApiToken).not.toHaveBeenCalled()
  const dialog = await screen.findByRole("alertdialog", { name: "Revogar CI?" })
  await userEvent.click(within(dialog).getByRole("button", { name: "Revogar" }))
  await waitFor(() => expect(api.revokeApiToken).toHaveBeenCalledWith("tok-1"))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Token CI revogado"))
})

it("diz qual token está parado até a pessoa entrar de novo", async () => {
  api.listApiTokens.mockResolvedValue([
    token({ needsLogin: true }),
    token({ id: "tok-2", name: "Velho", expired: true, needsLogin: true }),
  ])
  api.listAllApiTokens.mockResolvedValue([token({ needsLogin: true })])
  const { unmount } = renderWithQuery(<ApiTokensSection />)
  expect(await screen.findAllByText("parado até você entrar de novo")).toHaveLength(1) // o vencido não volta com o login
  unmount()
  renderWithQuery(<ApiTokensBlock />)
  expect(await screen.findByText("parado até a pessoa entrar de novo")).toBeTruthy()
})

it("com os tokens desligados, avisa e não oferece criar", async () => {
  api.getApiTokenPolicy.mockResolvedValue({ enabled: false, maxDays: 90, loginDays: 30 })
  api.listApiTokens.mockResolvedValue([token()])
  const { unmount } = renderWithQuery(<ApiTokensSection />)
  expect(await screen.findByText("A organização desligou os tokens de API")).toBeTruthy()
  expect(screen.getByText(/fale com quem administra/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Novo token" })).toBeNull()
  expect(screen.getByRole("button", { name: "Revogar CI" })).toBeTruthy()
  unmount()
  renderWithQuery(<ApiTokensSection />, { can: ADMIN_CAN })
  expect(await screen.findByText(/abra Acesso/)).toBeTruthy()
})

it("avisa quando não consegue ler, e tenta de novo", async () => {
  api.listApiTokens.mockRejectedValueOnce(new Error("fora do ar"))
  renderWithQuery(<ApiTokensSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Tentar de novo" }))
  expect(await screen.findByText(/Nenhum token/)).toBeTruthy()
})

it("deixa o administrador ligar, encurtar a validade e revogar o de outra pessoa", async () => {
  api.getApiTokenPolicy.mockResolvedValue({ enabled: false, maxDays: 90, loginDays: 30 })
  api.listAllApiTokens.mockResolvedValue([token({ owner: "Bia", ownerEmail: "bia@example.com" })])
  renderWithQuery(<ApiTokensBlock />)
  await userEvent.click(await screen.findByRole("switch", { name: "Deixar criar e usar tokens" }))
  await waitFor(() => expect(api.setApiTokenPolicy).toHaveBeenCalledWith({ enabled: true, maxDays: 90, loginDays: 30 }))
  const days = screen.getByLabelText("Validade máxima, em dias")
  await userEvent.clear(days)
  await userEvent.type(days, "400")
  expect((screen.getByRole("button", { name: "Salvar" }) as HTMLButtonElement).disabled).toBe(true)
  await userEvent.clear(days)
  await userEvent.type(days, "30{Enter}")
  await waitFor(() =>
    expect(api.setApiTokenPolicy).toHaveBeenCalledWith({ enabled: false, maxDays: 30, loginDays: 30 })
  )
  const login = screen.getByLabelText("Exigir login a cada quantos dias")
  await userEvent.clear(login)
  expect((screen.getAllByRole("button", { name: "Salvar" }).at(-1) as HTMLButtonElement).disabled).toBe(true)
  await userEvent.type(login, "0{Enter}")
  await waitFor(() => expect(api.setApiTokenPolicy).toHaveBeenCalledWith({ enabled: false, maxDays: 90, loginDays: 0 }))
  expect(screen.getByText(/bia@example.com/)).toBeTruthy()
  expect(screen.getByRole("button", { name: "Revogar CI, de Bia" })).toBeTruthy()
})

it("diz ao administrador que ninguém tem token, ou que não conseguiu ler", async () => {
  const { unmount } = renderWithQuery(<ApiTokensBlock />)
  expect(await screen.findByText("Ninguém criou um token ainda.")).toBeTruthy()
  unmount()
  api.listAllApiTokens.mockRejectedValueOnce(new Error("fora do ar"))
  renderWithQuery(<ApiTokensBlock />)
  await userEvent.click(await screen.findByRole("button", { name: "Tentar de novo" }))
  expect(await screen.findByText("Ninguém criou um token ainda.")).toBeTruthy()
})

it("duplica um token sem o valor e só com o que a pessoa ainda pode", async () => {
  api.listApiTokens.mockResolvedValue([token({ scopes: ["sandboxes:write", "audit:read"] })])
  api.createApiToken.mockResolvedValue({ ...token({ id: "tok-2" }), secret: "rat_novo" })
  renderWithQuery(<ApiTokensSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Duplicar CI" }))
  expect(screen.getByLabelText("Nome")).toHaveFocus()
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(await screen.findByRole("button", { name: "Duplicar CI" })).toHaveFocus()
  await userEvent.click(screen.getByRole("button", { name: "Duplicar CI" }))
  await userEvent.click(screen.getByRole("button", { name: "Criar token" }))
  await waitFor(() =>
    expect(api.createApiToken).toHaveBeenCalledWith({
      name: "CI (cópia)",
      scopes: ["sandboxes:write"],
      expiresInDays: 30,
    })
  )
  expect(await screen.findByText("rat_novo")).toBeInTheDocument()
  expect(screen.getByRole("alert")).toHaveFocus()
})

it("quem administra não duplica o token de outra pessoa", async () => {
  api.listAllApiTokens.mockResolvedValue([token()])
  renderWithQuery(<ApiTokensBlock />, { can: ADMIN_CAN })
  expect(await screen.findByRole("button", { name: /^Revogar CI/ })).toBeInTheDocument()
  expect(screen.queryByRole("button", { name: "Duplicar CI" })).toBeNull()
})
