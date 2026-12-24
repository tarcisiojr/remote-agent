import { act, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { ChatAccountsBlock } from "./chat-accounts-block"

const { api, toast } = vi.hoisted(() => ({
  api: { listChatAccounts: vi.fn(), createChatCode: vi.fn(), unlinkChatAccount: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const account = { service: "slack", name: "Slack", app: "agentes (Acme)", linked: false }

beforeEach(() => {
  vi.clearAllMocks()
  vi.useFakeTimers({ shouldAdvanceTime: true })
  api.listChatAccounts.mockResolvedValue({ items: [account], content: true })
  api.createChatCode.mockImplementation(async () => ({
    code: "K7QFM-2XWPA",
    expiresAt: new Date(Date.now() + 600_000).toISOString(),
  }))
  api.unlinkChatAccount.mockResolvedValue(undefined)
})
afterEach(() => vi.useRealTimers())

const user = () => userEvent.setup({ advanceTimers: vi.advanceTimersByTime })

it("mostra o código e percebe sozinha quando a conta é ligada", async () => {
  renderWithQuery(<ChatAccountsBlock />)
  await user().click(await screen.findByRole("button", { name: "Ligar conta" }))
  expect(await screen.findByText("K7QFM-2XWPA")).toBeVisible()
  expect(document.activeElement).toHaveTextContent("K7QFM-2XWPA")
  api.listChatAccounts.mockResolvedValue({
    items: [{ ...account, linked: true, as: "Ana", id: "U02ABC" }],
    content: true,
  })
  await act(() => vi.advanceTimersByTimeAsync(3_100))
  expect((await screen.findByText(/Conta ligada: Ana/)).textContent).toBe("Conta ligada: Ana (ID U02ABC)")
  expect(screen.queryByText("K7QFM-2XWPA")).toBeNull()
})

it("tira o código da tela quando ele vence", async () => {
  renderWithQuery(<ChatAccountsBlock />)
  await user().click(await screen.findByRole("button", { name: "Ligar conta" }))
  await screen.findByText("K7QFM-2XWPA")
  await act(() => vi.advanceTimersByTimeAsync(600_100))
  expect(await screen.findByText(/O código venceu/)).toBeVisible()
  expect(screen.queryByText("K7QFM-2XWPA")).toBeNull()
  expect(screen.getByRole("button", { name: "Ligar conta" })).toBeVisible()
})

it("desfaz a ligação depois de confirmar", async () => {
  api.listChatAccounts.mockResolvedValue({ items: [{ ...account, linked: true }], content: true })
  renderWithQuery(<ChatAccountsBlock />)
  await user().click(await screen.findByRole("button", { name: "Desligar a conta do Slack" }))
  await user().click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Desligar" }))
  await waitFor(() => expect(api.unlinkChatAccount).toHaveBeenCalledWith("slack"))
})

it("diz o que pode ir para o chat e que nem todo agente aceita", async () => {
  const { unmount } = renderWithQuery(<ChatAccountsBlock />)
  expect(await screen.findByText(/Aprovar um comando ou um plano continua sendo só na sessão/)).toBeVisible()
  expect(screen.getByText(/Nem todo agente informa/)).toBeVisible()
  unmount()
  api.listChatAccounts.mockResolvedValue({ items: [account], content: false })
  renderWithQuery(<ChatAccountsBlock />)
  expect(await screen.findByText(/não deixa a conversa sair para o chat/)).toBeVisible()
  expect(screen.queryByText(/Nem todo agente informa/)).toBeNull()
})

it("some sem canal na organização e mostra as falhas", async () => {
  api.listChatAccounts.mockResolvedValue({ items: [], content: false })
  const { container, unmount } = renderWithQuery(<ChatAccountsBlock />)
  await waitFor(() => expect(container.textContent).toBe(""))
  unmount()
  api.listChatAccounts.mockResolvedValue({ items: [account], content: true })
  api.createChatCode.mockRejectedValue(new Error("canal desligado"))
  const again = renderWithQuery(<ChatAccountsBlock />)
  await user().click(await screen.findByRole("button", { name: "Ligar conta" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível gerar o código", { description: "canal desligado" })
  )
  again.unmount()
  api.listChatAccounts.mockRejectedValue(new Error("banco fora"))
  renderWithQuery(<ChatAccountsBlock />)
  expect(await screen.findByText(/banco fora/)).toBeTruthy()
})
