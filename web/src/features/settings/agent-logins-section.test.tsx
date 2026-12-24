import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { AgentLogin, AgentLogins } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { AgentLoginNotice } from "./agent-login-notice"
import { AgentLoginsSection } from "./agent-logins-section"

const { api, toast } = vi.hoisted(() => ({
  api: { getAgentLogins: vi.fn(), confirmAgentLogin: vi.fn(), eraseAgentLogin: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))
vi.mock("sonner", () => ({ toast }))

const claude = (p: Partial<AgentLogin> = {}): AgentLogin => ({
  agent: "claude",
  name: "Claude Code",
  state: "known",
  account: "org-a",
  seenAt: "2026-12-23T11:00:00Z",
  hint: "Veja o orgId.",
  ...p,
})
const ASKED = claude({ state: "asked", account: "org-b", previous: "org-a", askedAt: "2026-12-23T11:00:00Z" })
let logins: AgentLogins

const show = (login: AgentLogin, confirm = true) => {
  logins = { confirm: { value: confirm, origin: "installation" }, items: [login] }
}

beforeEach(() => {
  vi.clearAllMocks()
  show(ASKED)
  api.getAgentLogins.mockImplementation(async () => logins)
  api.confirmAgentLogin.mockImplementation(async () => show(claude({ account: "org-b" })))
  api.eraseAgentLogin.mockImplementation(async () => show(claude({ state: "none", account: "" })))
})

it("mostra de qual conta para qual, e confirma a que a pessoa viu", async () => {
  renderWithQuery(<AgentLoginsSection />)
  const row = (await screen.findByText("Claude Code")).closest("li")!
  expect(within(row).getByText("Antes").nextSibling?.textContent).toBe("org-a")
  expect(within(row).getByText("Agora").nextSibling?.textContent).toBe("org-b")
  expect(within(row).getByText(/Veja o orgId/)).toBeTruthy()

  await userEvent.click(screen.getByRole("button", { name: "Fui eu: usar esta conta" }))
  expect(api.confirmAgentLogin).toHaveBeenCalledWith("claude", "org-b")
  await waitFor(() => expect(screen.queryByText("Antes")).toBeNull())
  expect(screen.getByText(/Conta conhecida/)).toBeTruthy()
})

it("não apaga nada antes de a pessoa confirmar", async () => {
  renderWithQuery(<AgentLoginsSection />)
  await userEvent.click(await screen.findByRole("button", { name: /^Não fui eu/ }))
  const dialog = await screen.findByRole("alertdialog")
  expect(dialog.textContent).toMatch(/suspenda/)
  expect(api.eraseAgentLogin).not.toHaveBeenCalled()
  await userEvent.click(within(dialog).getByRole("button", { name: "Apagar o login" }))
  expect(api.eraseAgentLogin).toHaveBeenCalledWith("claude", "org-b")
  expect(await screen.findByText(/Nenhum login guardado/)).toBeTruthy()
})

it("relê a conta quando a resposta é recusada", async () => {
  api.confirmAgentLogin.mockImplementation(async () => {
    show({ ...ASKED, account: "org-c" })
    throw new Error("o login mudou de novo")
  })
  renderWithQuery(<AgentLoginsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Fui eu: usar esta conta" }))
  expect(await screen.findByText("org-c")).toBeTruthy()
  expect(toast.error).toHaveBeenCalled()
})

it("diz quando não dá para conferir", async () => {
  show(claude({ state: "unknown", account: "" }), false)
  renderWithQuery(<AgentLoginsSection />)
  expect(await screen.findByText(/não diz de que conta é/)).toBeTruthy()
  expect(screen.getByText(/A organização desligou a conferência/)).toBeTruthy()
  expect(screen.getByRole("button", { name: "Apagar o login do Claude Code" })).toBeTruthy()
})

it("no agente que não divide o login, não há o que apagar", async () => {
  show(claude({ agent: "opencode", name: "OpenCode", state: "apart", account: "", hint: undefined }))
  renderWithQuery(<AgentLoginsSection />)
  expect(await screen.findByText(/não passa de uma sandbox para outra/)).toBeTruthy()
  expect(screen.queryByRole("button")).toBeNull()
})

it("diz de um agente cadastrado que não dá para conferir", async () => {
  show(claude({ agent: "interno", name: "Interno", state: "unchecked", account: "", seenAt: undefined }))
  renderWithQuery(<AgentLoginsSection />)
  expect(await screen.findByText(/não informa de que conta é. Não dá para conferir/)).toBeTruthy()
  expect(screen.queryByRole("button")).toBeNull()
})

it("tenta de novo quando a lista não carrega", async () => {
  api.getAgentLogins.mockRejectedValueOnce(new Error("fora do ar"))
  renderWithQuery(<AgentLoginsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Tentar de novo" }))
  expect(await screen.findByText("Claude Code")).toBeTruthy()
})

it("a faixa pergunta em qualquer tela, e some sem pergunta", async () => {
  const onAnswer = vi.fn()
  const { unmount } = renderWithQuery(<AgentLoginNotice onAnswer={onAnswer} />)
  expect(await screen.findByText("O login do Claude Code mudou de conta. Foi você?")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Conferir" }))
  expect(onAnswer).toHaveBeenCalled()
  unmount()

  // Com a regra desligada, nada está parado: não há o que perguntar.
  show(ASKED, false)
  renderWithQuery(<AgentLoginNotice onAnswer={onAnswer} />)
  await waitFor(() => expect(api.getAgentLogins).toHaveBeenCalledTimes(2))
  expect(screen.getByRole("status").textContent).toBe("")
})

it("depois de apagado, um login novo pergunta sem inventar uma conta de antes", async () => {
  show(claude({ state: "asked", account: "org-b", fresh: true, askedAt: "2026-12-23T11:00:00Z" }))
  renderWithQuery(
    <>
      <AgentLoginNotice onAnswer={vi.fn()} />
      <AgentLoginsSection />
    </>
  )
  expect(await screen.findByText("Há um login novo do Claude Code. Foi você?")).toBeTruthy()
  expect(screen.getByText(/Há um login novo, e ele espera/)).toBeTruthy()
  expect(screen.getByText("Antes").nextSibling?.textContent).toBe("Nenhuma")
})

it("o que não é um login só dá para apagar", async () => {
  show(claude({ state: "asked", account: "", previous: "org-a", odd: true, askedAt: "2026-12-23T11:00:00Z" }))
  renderWithQuery(<AgentLoginsSection />)
  expect(await screen.findByText(/algo que nenhum agente grava/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: /Fui eu/ })).toBeNull()
  expect(screen.getByRole("button", { name: "Apagar o login do Claude Code" })).toBeTruthy()
})

it("diz o que aceitar uma conta desconhecida implica", async () => {
  show({ ...ASKED, account: "" })
  renderWithQuery(<AgentLoginsSection />)
  expect(await screen.findByText(/qualquer outro que não diga de que conta é passa sem perguntar/)).toBeTruthy()
  expect(screen.queryByText(/Veja o orgId/)).toBeNull()
})

it("quem não opera agentes não consulta os logins", async () => {
  renderWithQuery(<AgentLoginNotice onAnswer={vi.fn()} />, { can: ["audit:read"] })
  expect(await screen.findByRole("status")).toBeTruthy()
  expect(api.getAgentLogins).not.toHaveBeenCalled()
})
