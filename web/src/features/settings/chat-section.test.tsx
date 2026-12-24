import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { ChatSection } from "./chat-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listChatChannels: vi.fn(),
    setChatChannel: vi.fn(),
    testChatChannel: vi.fn(),
    deleteChatChannel: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const slack = {
  service: "slack",
  name: "Slack",
  configured: true,
  enabled: true,
  app: "agentes (Acme)",
  endpoint: "https://agentes.example.com/api/hooks/chat/slack",
  people: 1,
}
const google = {
  service: "google-chat",
  name: "Google Chat",
  configured: false,
  enabled: false,
  endpoint: "https://agentes.example.com/api/hooks/chat/google-chat",
  people: 0,
}

beforeEach(() => {
  vi.clearAllMocks()
  api.listChatChannels.mockResolvedValue([slack])
  api.setChatChannel.mockResolvedValue(undefined)
  api.testChatChannel.mockResolvedValue(undefined)
  api.deleteChatChannel.mockResolvedValue(undefined)
})

it("liga um canal novo só com todos os segredos, que não ficam à vista", async () => {
  api.listChatChannels.mockResolvedValue([{ ...slack, configured: false, enabled: false, people: 0 }])
  renderWithQuery(<ChatSection onOpen={vi.fn()} />)
  const save = await screen.findByRole("button", { name: "Conferir e ligar" })
  expect(screen.getByText("Não configurado")).toBeVisible()
  const secret = screen.getByLabelText("Signing Secret")
  expect(secret).toHaveAttribute("type", "password")
  await userEvent.type(secret, "s1")
  expect(save).toBeDisabled()
  await userEvent.type(screen.getByLabelText("Token do bot"), "xoxb-1")
  await userEvent.click(save)
  await waitFor(() =>
    expect(api.setChatChannel).toHaveBeenCalledWith("slack", {
      enabled: true,
      secrets: { signingSecret: "s1", botToken: "xoxb-1" },
    })
  )
})

it("mostra a recusa do serviço e guarda o que foi digitado", async () => {
  api.listChatChannels.mockResolvedValue([google])
  api.setChatChannel.mockRejectedValue(new Error("a chave não vale"))
  renderWithQuery(<ChatSection onOpen={vi.fn()} />)
  const key = await screen.findByLabelText("Chave da conta de serviço")
  await userEvent.click(key)
  await userEvent.paste('{"type":"service_account"}')
  await userEvent.click(screen.getByRole("button", { name: "Conferir e ligar" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("O Google Chat não aceitou", { description: "a chave não vale" })
  )
  expect(key).toHaveValue('{"type":"service_account"}')
})

it("desliga, testa e troca só o segredo que mudou, sem religar o canal", async () => {
  renderWithQuery(<ChatSection onOpen={vi.fn()} />)
  expect(await screen.findByText(slack.endpoint)).toBeVisible()
  expect(screen.getByText(/1 pessoa ligou a conta/)).toBeVisible()
  await userEvent.click(screen.getByRole("button", { name: "Testar" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Os segredos valem", expect.anything()))

  api.listChatChannels.mockResolvedValue([{ ...slack, enabled: false }])
  await userEvent.click(screen.getByRole("switch", { name: "Canal ligado" }))
  expect(api.setChatChannel).toHaveBeenLastCalledWith("slack", { enabled: false })
  expect(await screen.findByText("Desligado")).toBeVisible()

  await userEvent.click(screen.getByRole("button", { name: "Trocar segredos" }))
  expect(screen.getByLabelText("Signing Secret")).toHaveFocus()
  await userEvent.type(screen.getByLabelText("Token do bot"), "xoxb-2")
  await userEvent.click(screen.getByRole("button", { name: "Conferir e trocar" }))
  await waitFor(() =>
    expect(api.setChatChannel).toHaveBeenLastCalledWith("slack", { enabled: false, secrets: { botToken: "xoxb-2" } })
  )
  expect(await screen.findByRole("button", { name: "Trocar segredos" })).toBeVisible()
})

it("remove o canal depois de confirmar", async () => {
  renderWithQuery(<ChatSection onOpen={vi.fn()} />)
  await userEvent.click(await screen.findByRole("button", { name: "Remover o canal do Slack" }))
  const dialog = await screen.findByRole("alertdialog")
  expect(within(dialog).getByText(/todas as contas ligadas são desfeitas/)).toBeVisible()
  expect(api.deleteChatChannel).not.toHaveBeenCalled()
  await userEvent.click(within(dialog).getByRole("button", { name: "Remover" }))
  await waitFor(() => expect(api.deleteChatChannel).toHaveBeenCalledWith("slack"))
})

it("leva à regra e mostra a falha ao carregar", async () => {
  const onOpen = vi.fn()
  const { unmount } = renderWithQuery(<ChatSection onOpen={onOpen} />)
  await userEvent.click(await screen.findByRole("button", { name: "Mudar a regra em Times" }))
  expect(onOpen).toHaveBeenCalledWith("teams")
  unmount()
  api.listChatChannels.mockRejectedValue(new Error("cofre fora"))
  renderWithQuery(<ChatSection onOpen={onOpen} />)
  expect(await screen.findByText(/cofre fora/)).toBeTruthy()
})
