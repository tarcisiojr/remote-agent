import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { PasswordSection } from "./password-section"

const { api, toast } = vi.hoisted(() => ({
  api: { changePassword: vi.fn(), listApiTokens: vi.fn(), listChatAccounts: vi.fn(), getSecondFactor: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

beforeEach(() => {
  vi.clearAllMocks()
  api.listApiTokens.mockResolvedValue([])
  api.listChatAccounts.mockResolvedValue({ items: [{ service: "slack", linked: false }], content: true })
  api.getSecondFactor.mockResolvedValue({ enabled: false, recoveryLeft: 0, required: false })
})

it("troca a senha só com a nova longa o bastante", async () => {
  api.changePassword.mockResolvedValue(undefined)
  renderWithQuery(<PasswordSection />)
  const submit = screen.getByRole("button", { name: "Trocar senha" }) as HTMLButtonElement
  await userEvent.type(screen.getByLabelText("Senha atual"), "velha")
  await userEvent.type(screen.getByLabelText("Nova senha"), "curta")
  expect(submit.disabled).toBe(true)
  await userEvent.type(screen.getByLabelText("Nova senha"), "-mas-agora-longa{Enter}")
  await waitFor(() => expect(api.changePassword).toHaveBeenCalledWith("velha", "curta-mas-agora-longa", false))
  expect(screen.queryByRole("checkbox")).toBeNull()
  expect(toast.success).toHaveBeenCalledWith("Senha trocada", expect.anything())
  expect((screen.getByLabelText("Senha atual") as HTMLInputElement).value).toBe("")
})

it("avisa quando a senha atual está errada", async () => {
  api.changePassword.mockRejectedValue(new Error("senha atual incorreta"))
  renderWithQuery(<PasswordSection />)
  await userEvent.type(screen.getByLabelText("Senha atual"), "errada")
  await userEvent.type(screen.getByLabelText("Nova senha"), "uma-senha-bem-longa")
  await userEvent.click(screen.getByRole("button", { name: "Trocar senha" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("oferece apagar os tokens de API a quem tem algum", async () => {
  api.changePassword.mockResolvedValue(undefined)
  api.listApiTokens.mockResolvedValue([{ id: "tok-1" }])
  renderWithQuery(<PasswordSection />)
  const revoke = await screen.findByRole("checkbox", { name: "Apagar também os meus tokens de API" })
  expect(revoke.getAttribute("aria-checked")).toBe("false")
  await userEvent.click(revoke)
  await userEvent.type(screen.getByLabelText("Senha atual"), "velha")
  await userEvent.type(screen.getByLabelText("Nova senha"), "uma-senha-bem-longa{Enter}")
  await waitFor(() => expect(api.changePassword).toHaveBeenCalledWith("velha", "uma-senha-bem-longa", true))
  await waitFor(() => expect(revoke.getAttribute("aria-checked")).toBe("false"))
  expect(toast.success).toHaveBeenCalledWith("Senha trocada", {
    description: expect.stringContaining("tokens de API, apagados"),
  })
})

it("oferece apagar os tokens mesmo sem conseguir listá-los", async () => {
  api.listApiTokens.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<PasswordSection />)
  expect(await screen.findByRole("checkbox")).toBeTruthy()
})

it("oferece desligar as contas de chat a quem ligou alguma", async () => {
  api.changePassword.mockResolvedValue(undefined)
  api.listChatAccounts.mockResolvedValue({ items: [{ service: "slack", linked: true }], content: true })
  renderWithQuery(<PasswordSection />)
  await userEvent.click(await screen.findByRole("checkbox", { name: "Desligar também as minhas contas de chat" }))
  expect(screen.getByText(/ligado a conta de chat dela/).textContent).not.toMatch(/scripts/)
  await userEvent.type(screen.getByLabelText("Senha atual"), "velha")
  await userEvent.type(screen.getByLabelText("Nova senha"), "uma-senha-bem-longa{Enter}")
  await waitFor(() => expect(api.changePassword).toHaveBeenCalledWith("velha", "uma-senha-bem-longa", true))
  expect(toast.success).toHaveBeenCalledWith("Senha trocada", {
    description: "Os outros navegadores foram desconectados, e as suas contas de chat, desligadas.",
  })
})

it("diz que os dois saem, a quem tem os dois", async () => {
  api.listApiTokens.mockResolvedValue([{ id: "tok-1" }])
  api.listChatAccounts.mockResolvedValue({ items: [{ service: "slack", linked: true }], content: true })
  renderWithQuery(<PasswordSection />)
  expect(
    await screen.findByRole("checkbox", {
      name: "Apagar também os meus tokens de API e desligar as minhas contas de chat",
    })
  ).toBeTruthy()
})
