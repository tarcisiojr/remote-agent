import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { RetentionSection } from "./retention-section"

const { api, toast } = vi.hoisted(() => ({
  api: { getRetention: vi.fn(), previewRetention: vi.fn(), setRetention: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const defaults = { auditDays: 0, taskDays: 0, usageDays: 400, revision: 0 }
const view = { retention: defaults, defaults, auditMinDays: 180, taskMinDays: 7, usageMinDays: 91 }

beforeEach(() => {
  vi.resetAllMocks()
  api.getRetention.mockResolvedValue(view)
  api.previewRetention.mockResolvedValue({ audit: 1200, tasks: 0, usage: 0, shortens: true })
  api.setRetention.mockResolvedValue(undefined)
})

const choose = async (field: string, option: string) => {
  await userEvent.click(await screen.findByRole("combobox", { name: field }))
  await userEvent.click(await screen.findByRole("option", { name: option }))
}
const button = (name: string) => screen.getByRole("button", { name }) as HTMLButtonElement

it("mostra o que seria apagado e só salva um prazo menor depois de confirmar", async () => {
  renderWithQuery(<RetentionSection onOpenLimits={vi.fn()} />)
  await screen.findByRole("combobox", { name: "Auditoria" })
  expect(button("Salvar").disabled).toBe(true)
  await choose("Auditoria", "1 ano")
  expect(await screen.findByText("1.200 registros da auditoria")).toBeTruthy()
  await userEvent.click(button("Salvar"))
  expect(api.setRetention).not.toHaveBeenCalled()
  expect((await screen.findByRole("alertdialog")).textContent).toContain("apaga 1.200 registros da auditoria")
  await userEvent.click(button("Cancelar"))
  expect(api.setRetention).not.toHaveBeenCalled()
  await userEvent.click(button("Salvar"))
  await userEvent.click(await screen.findByRole("button", { name: "Salvar e apagar" }))
  await waitFor(() => expect(api.setRetention).toHaveBeenCalledWith({ ...defaults, auditDays: 365 }, true))
  expect(toast.success).toHaveBeenCalledWith("Prazos salvos")
})

it("salva direto um prazo maior", async () => {
  api.previewRetention.mockResolvedValue({ audit: 0, tasks: 0, usage: 0, shortens: false })
  renderWithQuery(<RetentionSection onOpenLimits={vi.fn()} />)
  await choose("Registros de execução", "2 anos")
  expect(await screen.findByText("Salvar não apaga nada agora.")).toBeTruthy()
  await userEvent.click(button("Salvar"))
  await waitFor(() => expect(api.setRetention).toHaveBeenCalledWith({ ...defaults, usageDays: 730 }, false))
})

it("não deixa salvar sem saber o que sai, e deixa desistir", async () => {
  api.previewRetention.mockRejectedValue(new Error("banco fora"))
  renderWithQuery(<RetentionSection onOpenLimits={vi.fn()} />)
  await choose("Tarefas e revisões encerradas", "90 dias")
  expect(await screen.findByText(/Não foi possível calcular.*banco fora/)).toBeTruthy()
  expect(button("Salvar").disabled).toBe(true)
  await userEvent.click(button("Descartar mudanças"))
  expect(screen.queryByText(/Não foi possível calcular/)).toBeNull()
})

it("recomeça com os prazos de quem salvou antes", async () => {
  api.setRetention.mockRejectedValue(new Error("outra pessoa mudou os prazos"))
  renderWithQuery(<RetentionSection onOpenLimits={vi.fn()} />)
  await choose("Auditoria", "1 ano")
  await screen.findByText("1.200 registros da auditoria")
  api.getRetention.mockResolvedValue({ ...view, retention: { ...defaults, auditDays: 730, revision: 1 } })
  await userEvent.click(button("Salvar"))
  await userEvent.click(await screen.findByRole("button", { name: "Salvar e apagar" }))
  await waitFor(() => expect(screen.getByRole("combobox", { name: "Auditoria" }).textContent).toContain("2 anos"))
  expect(toast.error).toHaveBeenCalled()
})

it("leva ao prazo das conversas e avisa quando não consegue ler", async () => {
  const onOpenLimits = vi.fn()
  api.getRetention.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<RetentionSection onOpenLimits={onOpenLimits} />)
  expect(await screen.findByText(/os prazos dos registros/)).toBeTruthy()
  await userEvent.click(button("Tempos e limites"))
  expect(onOpenLimits).toHaveBeenCalled()
})
