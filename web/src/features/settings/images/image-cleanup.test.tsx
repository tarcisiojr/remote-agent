import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { DiskRecovery, ImageCleanup } from "@/lib/api"
import { ADMIN_CAN, renderWithQuery } from "@/test/render"
import { ImageCleanupBlock } from "./image-cleanup"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getImageCleanup: vi.fn(),
    setImageCleanup: vi.fn(),
    deleteImageLeftover: vi.fn(),
    compactRegistry: vi.fn(),
  },
  toast: { error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const leftover = (n: number) => ({
  ref: `10.0.0.1:5000/remote-agents/blueprint-api:${n}`,
  bytes: n * 1e9,
  since: "2026-12-01T12:00:00Z",
})
const cleanup = (p: Partial<ImageCleanup> = {}): ImageCleanup => ({
  supported: true,
  mode: "report",
  waitDays: 7,
  lastRunAt: "2026-12-12T12:00:00Z",
  leftovers: [leftover(1), leftover(2)],
  totalBytes: 3e9,
  ...p,
})
const disk = (p: Partial<DiskRecovery> = {}): DiskRecovery => ({
  available: true,
  pending: true,
  pendingBytes: 1.6e9,
  paused: false,
  ...p,
})

beforeEach(() => {
  vi.clearAllMocks()
  api.setImageCleanup.mockImplementation(async (s) => cleanup({ mode: s.mode }))
  api.deleteImageLeftover.mockResolvedValue(undefined)
  api.compactRegistry.mockResolvedValue(undefined)
})

const open = async (data: ImageCleanup) => {
  api.getImageCleanup.mockResolvedValue(data)
  renderWithQuery(<ImageCleanupBlock />, { can: ADMIN_CAN })
  await waitFor(() => expect(api.getImageCleanup).toHaveBeenCalled())
}
const mode = () => screen.findByLabelText("O que fazer com elas")

it("nasce desligada, e apagar só abre depois de um relatório", async () => {
  await open(cleanup({ mode: "off", lastRunAt: undefined, leftovers: [], totalBytes: 0 }))
  await userEvent.click(await mode())
  const later = await screen.findByRole("option", { name: "Apagar depois de 7 dias sem uso (relate primeiro)" })
  expect(later).toHaveAttribute("aria-disabled", "true")
  expect(screen.queryByText("Nenhuma imagem sem uso.")).toBeNull()
  await userEvent.click(screen.getByRole("option", { name: "Só relatar" }))
  await waitFor(() => expect(api.setImageCleanup).toHaveBeenCalledWith({ mode: "report" }))
  expect(await screen.findByText("2 imagens sem uso, cerca de 3 GB")).toBeTruthy()
})

it("liga a exclusão só depois de confirmar", async () => {
  await open(cleanup())
  const choose = async () => {
    await userEvent.click(await mode())
    await userEvent.click(await screen.findByRole("option", { name: "Apagar depois de 7 dias sem uso" }))
    return within(await screen.findByRole("alertdialog", { name: "Apagar imagens sem uso?" }))
  }
  let dialog = await choose()
  expect(dialog.getByText(/^As 2 imagens da lista serão apagadas quando completarem 7 dias nela/)).toBeTruthy()
  await userEvent.click(dialog.getByRole("button", { name: "Cancelar" }))
  expect(api.setImageCleanup).not.toHaveBeenCalled()
  dialog = await choose()
  await userEvent.click(dialog.getByRole("button", { name: "Ligar a limpeza" }))
  await waitFor(() => expect(api.setImageCleanup).toHaveBeenCalledWith({ mode: "delete" }))
})

it("lista as imagens, e apaga uma antes da hora", async () => {
  const many = [1, 2, 3, 4, 5, 6].map((n) => ({ ...leftover(n), deletesAt: "2026-12-20T12:00:00Z" }))
  await open(cleanup({ mode: "delete", leftovers: [...many, { ...leftover(7), bytes: 0 }], totalBytes: 21e9 }))
  const list = within(await screen.findByRole("list", { name: "Imagens sem uso" }))
  expect(list.getAllByRole("listitem")).toHaveLength(5)
  expect(list.getByText("1 GB. Sem uso desde 01/12/2026. Sai em 20/12/2026.")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Mostrar todas as 7" }))
  expect(list.getByText(/^Divide o espaço com outra/)).toBeTruthy()

  api.deleteImageLeftover.mockRejectedValue(new Error("Algo ainda usa esta imagem."))
  await userEvent.click(list.getByRole("button", { name: "Apagar agora remote-agents/blueprint-api:2" }))
  await userEvent.click(await screen.findByRole("button", { name: "Apagar" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("A imagem não foi apagada", { description: "Algo ainda usa esta imagem." })
  )
  expect(api.deleteImageLeftover.mock.calls[0][0]).toBe("10.0.0.1:5000/remote-agents/blueprint-api:2")
  // A lista é lida de novo: a que voltou a ser usada saiu dela.
  await waitFor(() => expect(api.getImageCleanup).toHaveBeenCalledTimes(2))
})

it("diz quando não há nenhuma, quando a lista está sendo feita e quando falhou", async () => {
  await open(cleanup({ leftovers: [], totalBytes: 0 }))
  expect(await screen.findByText("Nenhuma imagem sem uso.")).toBeTruthy()
  expect(screen.queryByText("Recuperar o disco")).toBeNull()
  document.body.innerHTML = ""
  await open(cleanup({ lastRunAt: undefined, leftovers: [], totalBytes: 0 }))
  expect(await screen.findByText(/^Fazendo a primeira lista/)).toBeTruthy()
  document.body.innerHTML = ""
  await open(cleanup({ lastError: "registry fora do ar" }))
  expect(await screen.findByText(/será tentada de novo em uma hora: registry fora do ar\./)).toBeTruthy()
})

it("recupera o disco a pedido ou numa hora do dia", async () => {
  await open(cleanup({ disk: disk() }))
  expect(await screen.findByText("Cerca de 1,6 GB a recuperar. Ainda não foi feito")).toBeTruthy()
  await userEvent.click(screen.getByLabelText("Recuperar o disco"))
  await userEvent.click(await screen.findByRole("option", { name: "Todo dia, às 3h" }))
  const timeZone = Intl.DateTimeFormat().resolvedOptions().timeZone
  await waitFor(() => expect(api.setImageCleanup).toHaveBeenCalledWith({ mode: "report", compactHour: 3, timeZone }))
})

it("avisa enquanto o registry está parado, e a hora escolhida segue com o modo", async () => {
  const chosen = disk({ hour: 3, timeZone: "America/Sao_Paulo", error: "sem permissão" })
  api.compactRegistry.mockImplementation(async () => {
    api.getImageCleanup.mockResolvedValue(cleanup({ disk: { ...chosen, requestedAt: "2026-12-12T12:00:00Z" } }))
  })
  await open(cleanup({ disk: chosen }))
  expect(await screen.findByText("A última tentativa falhou: sem permissão.")).toBeTruthy()
  await userEvent.click(await mode())
  await userEvent.click(await screen.findByRole("option", { name: "Desligado" }))
  await waitFor(() =>
    expect(api.setImageCleanup).toHaveBeenCalledWith({ mode: "off", compactHour: 3, timeZone: "America/Sao_Paulo" })
  )
})

it("não dá por feita a recuperação que ninguém conferiu, e diz quando desistiu", async () => {
  const chosen = disk({ hour: 3, timeZone: "UTC", doubt: "o registry não respondeu à conferência", paused: true })
  await open(cleanup({ disk: chosen }))
  expect(
    await screen.findByText("A última recuperação não foi conferida: o registry não respondeu à conferência.")
  ).toBeTruthy()
  expect(screen.getByText(/A plataforma não tenta mais sozinha/)).toBeTruthy()
  document.body.innerHTML = ""
  await open(cleanup({ mode: "off", leftovers: [], disk: disk({ hour: 3, timeZone: "UTC" }) }))
  expect(await screen.findByText("Com a limpeza desligada, ele só para quando você pedir.")).toBeTruthy()
})

it("pede o disco de volta e espera", async () => {
  api.compactRegistry.mockImplementation(async () => {
    api.getImageCleanup.mockResolvedValue(cleanup({ disk: disk({ requestedAt: "2026-12-12T12:00:00Z" }) }))
  })
  await open(cleanup({ disk: disk() }))
  await userEvent.click(await screen.findByRole("button", { name: "Recuperar o disco agora" }))
  await userEvent.click(await screen.findByRole("button", { name: "Recuperar o disco" }))
  expect(await screen.findByText("Recuperando o disco. Builds novos esperam na fila.")).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Recuperar o disco agora" })).toBeNull()
})

it("diz o que fazer onde a plataforma não recupera nem apaga", async () => {
  await open(cleanup({ disk: disk({ available: false }) }))
  expect(await screen.findByText("registry.compact.enabled")).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Recuperar o disco agora" })).toBeNull()
  document.body.innerHTML = ""
  await open(cleanup({ supported: false, mode: "off", leftovers: [], lastRunAt: undefined }))
  expect(await screen.findByText(/registry externo/)).toBeTruthy()
  document.body.innerHTML = ""
  api.getImageCleanup.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<ImageCleanupBlock />, { can: ADMIN_CAN })
  expect(await screen.findByText(/fora do ar/)).toBeTruthy()
})
