import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { CopyRow } from "./copy-row"

const { toast } = vi.hoisted(() => ({ toast: { success: vi.fn(), error: vi.fn() } }))
vi.mock("sonner", () => ({ toast }))

beforeEach(() => vi.clearAllMocks())

it("copia o valor e avisa", async () => {
  const user = userEvent.setup()
  render(<CopyRow label="Segredo" value="abc123" />)
  await user.click(screen.getByRole("button", { name: "Copiar Segredo" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Copiado", { description: "Segredo" }))
  expect(await navigator.clipboard.readText()).toBe("abc123")
})

it("orienta a copiar à mão quando o navegador recusa", async () => {
  const user = userEvent.setup()
  vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new Error("negado"))
  render(<CopyRow label="URL" value="https://x" />)
  await user.click(screen.getByRole("button", { name: "Copiar URL" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalledWith("Não foi possível copiar", expect.anything()))
})
