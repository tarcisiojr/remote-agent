import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Limits } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { LimitsSection } from "./limits-section"

const { api, toast } = vi.hoisted(() => ({
  api: { getLimits: vi.fn(), previewLimits: vi.fn(), setLimits: vi.fn(), resetLimits: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const defaults: Limits = {
  idleSuspend: 3600,
  doneSuspend: 300,
  doneKeep: 7 * 86400,
  keepSuspended: 0,
  keepOnMax: 8 * 3600,
  sandboxesPerUser: 5,
  runningPerUser: 0,
  pinnedPerUser: 3,
  sizes: [],
  notesPerHour: 30,
  eventsPerHour: 10,
  agentTokenTTL: 3600,
  printKeep: 7 * 86400,
}

const usage = { running: 4, suspended: 9, scheduled: 0, held: 0 }
const NO_EFFECT = { suspended: 0, deleted: 0, silent: 0, held: 0, overRunning: 0, resized: 0 }

beforeEach(() => {
  vi.clearAllMocks()
  api.getLimits.mockResolvedValue({ limits: { ...defaults, sandboxesPerUser: 8 }, defaults, usage })
  api.previewLimits.mockResolvedValue(NO_EFFECT)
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

it("muda a validade do acesso das sandboxes", async () => {
  renderWithQuery(<LimitsSection />)
  await userEvent.click(await screen.findByRole("combobox", { name: "Validade do acesso da sandbox à plataforma" }))
  expect(await screen.findByRole("option", { name: "1 hora (padrão)" })).toBeTruthy()
  await userEvent.click(screen.getByRole("option", { name: "15 minutos" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.setLimits).toHaveBeenCalledWith({ ...defaults, sandboxesPerUser: 8, agentTokenTTL: 900 })
  )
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
  api.getLimits.mockResolvedValue({ limits: defaults, defaults, usage })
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

it("mostra o que há hoje e o efeito da mudança antes de salvar", async () => {
  api.previewLimits.mockResolvedValue({ ...NO_EFFECT, deleted: 12 })
  renderWithQuery(<LimitsSection />)
  expect(await screen.findByText("Agora: 4 ligadas e 9 suspensas.")).toBeTruthy()
  expect(api.previewLimits).not.toHaveBeenCalled()

  await userEvent.click(screen.getByRole("combobox", { name: "Apagar a suspensa após" }))
  await userEvent.click(await screen.findByRole("option", { name: "30 dias" }))
  expect(await screen.findByText("12 sandboxes seriam apagadas em 7 dias, com aviso ao dono.")).toBeTruthy()
  expect(api.previewLimits).toHaveBeenCalledWith({ ...defaults, sandboxesPerUser: 8, keepSuspended: 30 * 86400 })
  expect(api.setLimits).not.toHaveBeenCalled()
})

it("diz quando a mudança não afeta nada, é recusada ou não pôde ser calculada", async () => {
  renderWithQuery(<LimitsSection />)
  const running = await screen.findByLabelText("Ligadas ao mesmo tempo, por pessoa")
  await userEvent.type(running, "3")
  expect(await screen.findByText("Salvar não muda nenhuma sandbox que existe hoje.")).toBeTruthy()

  api.previewLimits.mockRejectedValue(
    Object.assign(new Error("valor fora do intervalo"), { code: "validation_failed" })
  )
  await userEvent.type(running, "0")
  expect(await screen.findByText("Não dá para salvar assim: valor fora do intervalo.")).toBeTruthy()

  api.previewLimits.mockRejectedValue(new Error("fora do ar"))
  await userEvent.type(screen.getByLabelText("Fixadas por pessoa"), "1")
  expect(await screen.findByText(/Não foi possível calcular o efeito/)).toBeTruthy()
})

it("monta o catálogo de tamanhos", async () => {
  renderWithQuery(<LimitsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Adicionar tamanho" }))
  await userEvent.type(screen.getByLabelText("Nome do tamanho 1"), "Grande")
  await userEvent.click(screen.getByRole("combobox", { name: "CPUs de Grande" }))
  await userEvent.click(await screen.findByRole("option", { name: "4 CPUs" }))
  await userEvent.click(screen.getByRole("combobox", { name: "Memória de Grande" }))
  await userEvent.click(await screen.findByRole("option", { name: "8 GB" }))
  await userEvent.click(screen.getByRole("button", { name: "Adicionar tamanho" }))
  await userEvent.click(screen.getByRole("button", { name: "Remover tamanho 2" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.setLimits).toHaveBeenCalledWith({
      ...defaults,
      sandboxesPerUser: 8,
      sizes: [{ name: "Grande", cpus: 4, memoryMb: 8192 }],
    })
  )
})

it("muda os outros tempos e limites das sandboxes", async () => {
  renderWithQuery(<LimitsSection />)
  await userEvent.click(await screen.findByRole("combobox", { name: "Manter ligada sem uso, no máximo" }))
  await userEvent.click(await screen.findByRole("option", { name: "Não permitir" }))
  await userEvent.clear(screen.getByLabelText("Fixadas por pessoa"))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.setLimits).toHaveBeenCalledWith({ ...defaults, sandboxesPerUser: 8, keepOnMax: 0, pinnedPerUser: 0 })
  )
})
