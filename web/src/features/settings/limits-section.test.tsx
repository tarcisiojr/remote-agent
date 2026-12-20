import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Limits } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { LimitsSection } from "./limits-section"

const { api, toast } = vi.hoisted(() => ({
  api: { getLimits: vi.fn(), setLimits: vi.fn(), resetLimits: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const defaults: Limits = {
  idleSuspend: 3600,
  doneSuspend: 300,
  doneKeep: 7 * 86400,
  sandboxesPerUser: 5,
  notesPerHour: 30,
  eventsPerHour: 10,
}

beforeEach(() => {
  vi.clearAllMocks()
  api.getLimits.mockResolvedValue({ limits: { ...defaults, sandboxesPerUser: 8 }, defaults })
  api.setLimits.mockResolvedValue(undefined)
  api.resetLimits.mockResolvedValue(undefined)
})

it("salva os tempos e limites alterados", async () => {
  renderWithQuery(<LimitsSection />)
  const count = await screen.findByLabelText("Sandboxes por pessoa")
  const save = screen.getByRole("button", { name: "Salvar" }) as HTMLButtonElement
  expect(save.disabled).toBe(true)
  await userEvent.clear(count)
  await userEvent.type(count, "12")
  await userEvent.click(screen.getByRole("combobox", { name: "Suspender quando ficar inativa" }))
  await userEvent.click(await screen.findByRole("option", { name: "Nunca suspender" }))
  await userEvent.click(save)
  await waitFor(() => expect(api.setLimits).toHaveBeenCalledWith({ ...defaults, sandboxesPerUser: 12, idleSuspend: 0 }))
  expect(toast.success).toHaveBeenCalledWith("Tempos e limites salvos")
})

it("descarta mudanças e volta aos padrões", async () => {
  renderWithQuery(<LimitsSection />)
  const count = await screen.findByLabelText("Comentários por hora, em cada tarefa")
  await userEvent.type(count, "0")
  await userEvent.click(screen.getByRole("button", { name: "Descartar mudanças" }))
  expect((count as HTMLInputElement).value).toBe("30")
  await userEvent.click(screen.getByRole("button", { name: "Voltar aos padrões" }))
  await waitFor(() => expect(api.resetLimits).toHaveBeenCalled())
})

it("não oferece voltar aos padrões quando já está neles, e avisa erros", async () => {
  api.getLimits.mockResolvedValue({ limits: defaults, defaults })
  api.setLimits.mockRejectedValue(new Error("falhou"))
  renderWithQuery(<LimitsSection />)
  const count = await screen.findByLabelText("Tarefas por hora, em cada gatilho de ferramenta")
  expect(screen.queryByRole("button", { name: "Voltar aos padrões" })).toBeNull()
  await userEvent.clear(count)
  await userEvent.type(count, "20")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("avisa quando não consegue ler os limites", async () => {
  api.getLimits.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<LimitsSection />)
  expect(await screen.findByText(/os tempos e limites/)).toBeTruthy()
})
