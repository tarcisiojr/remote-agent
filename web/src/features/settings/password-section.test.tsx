import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { PasswordSection } from "./password-section"

const { api, toast } = vi.hoisted(() => ({
  api: { changePassword: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

beforeEach(() => vi.clearAllMocks())

it("troca a senha só com a nova longa o bastante", async () => {
  api.changePassword.mockResolvedValue(undefined)
  renderWithQuery(<PasswordSection />)
  const submit = screen.getByRole("button", { name: "Trocar senha" }) as HTMLButtonElement
  await userEvent.type(screen.getByLabelText("Senha atual"), "velha")
  await userEvent.type(screen.getByLabelText("Nova senha"), "curta")
  expect(submit.disabled).toBe(true)
  await userEvent.type(screen.getByLabelText("Nova senha"), "-mas-agora-longa{Enter}")
  await waitFor(() => expect(api.changePassword).toHaveBeenCalledWith("velha", "curta-mas-agora-longa"))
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
