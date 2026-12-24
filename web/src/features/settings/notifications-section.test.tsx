import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { NotificationsSection } from "./notifications-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getNotifications: vi.fn(),
    listChatAccounts: vi.fn(),
    connectGoogleChat: vi.fn(),
    disconnectGoogleChat: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const hook = "https://chat.googleapis.com/v1/spaces/AAA/messages?key=k&token=t"

beforeEach(() => {
  vi.clearAllMocks()
  api.getNotifications.mockResolvedValue({ googleChat: false })
  api.listChatAccounts.mockResolvedValue({ items: [], content: false })
  api.connectGoogleChat.mockResolvedValue(undefined)
  api.disconnectGoogleChat.mockResolvedValue(undefined)
})

it("liga os avisos no Google Chat", async () => {
  renderWithQuery(<NotificationsSection />)
  const field = await screen.findByLabelText("Webhook do espaço no Google Chat")
  const submit = screen.getByRole("button", { name: "Ligar avisos" })
  expect(submit).toBeDisabled()
  await userEvent.type(field, ` ${hook} `)
  api.getNotifications.mockResolvedValue({ googleChat: true })
  await userEvent.click(submit)
  await waitFor(() => expect(api.connectGoogleChat).toHaveBeenCalledWith(hook))
  expect(await screen.findByText("Os avisos chegam no seu espaço do Google Chat.")).toBeTruthy()
  expect(toast.success).toHaveBeenCalledWith("Avisos ligados", expect.anything())
})

it("avisa quando o Google Chat recusa", async () => {
  api.connectGoogleChat.mockRejectedValue(new Error("o Google Chat recusou o aviso (404)"))
  renderWithQuery(<NotificationsSection />)
  await userEvent.type(await screen.findByLabelText("Webhook do espaço no Google Chat"), hook)
  await userEvent.click(screen.getByRole("button", { name: "Ligar avisos" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível ligar os avisos", {
      description: "o Google Chat recusou o aviso (404)",
    })
  )
  expect(screen.getByLabelText("Webhook do espaço no Google Chat")).toBeTruthy()
})

it("desliga os avisos", async () => {
  api.getNotifications.mockResolvedValue({ googleChat: true })
  renderWithQuery(<NotificationsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Desligar" }))
  await waitFor(() => expect(api.disconnectGoogleChat).toHaveBeenCalled())
})

it("mostra a falha ao carregar", async () => {
  api.getNotifications.mockRejectedValue(new Error("cofre fora"))
  renderWithQuery(<NotificationsSection />)
  expect(await screen.findByText(/cofre fora/)).toBeTruthy()
})
