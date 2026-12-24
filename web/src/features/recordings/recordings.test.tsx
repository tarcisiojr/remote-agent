import { act, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Recording, SessionRecording } from "@/lib/api"
import { effectiveRecording } from "@/lib/recordings"
import { renderWithQuery } from "@/test/render"
import { RecordPopover } from "./record-popover"
import { RecordingStrip } from "./recording-strip"
import { RecordingsSection } from "./recordings-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getSessionRecording: vi.fn(),
    startRecording: vi.fn(),
    stopRecording: vi.fn(),
    listRecordings: vi.fn(),
    deleteRecording: vi.fn(),
    recordingDownloadUrl: (r: { id: string }) => `/baixar/${r.id}`,
  },
  toast: { success: vi.fn(), warning: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))
vi.mock("./recording-player", () => ({ default: ({ id }: { id: string }) => <p>tocando {id}</p> }))

const now = new Date(2026, 11, 22, 14, 0)
const recording = (p: Partial<Recording> = {}): Recording => ({
  id: "rec-1",
  sandboxId: "sbx-1",
  sandboxTitle: "Loja",
  session: "fix",
  startedAt: new Date(2026, 11, 22, 13, 50).toISOString(),
  recording: false,
  end: "stopped",
  bytes: 2048,
  durationMs: 65_000,
  expiresAt: new Date(Date.now() + 10.5 * 86_400_000).toISOString(),
  ...p,
})
const live = recording({ recording: true, end: undefined })
const state = (p: Partial<SessionRecording> = {}): SessionRecording => ({
  policy: effectiveRecording({ enabled: true }),
  available: true,
  ...p,
})

beforeEach(() => {
  vi.resetAllMocks()
  api.getSessionRecording.mockResolvedValue(state())
  api.listRecordings.mockResolvedValue([recording()])
  api.startRecording.mockResolvedValue(live)
  api.stopRecording.mockResolvedValue(undefined)
  api.deleteRecording.mockResolvedValue(undefined)
})

const strip = (listed = false) => <RecordingStrip sandboxId="sbx-1" session="fix" listed={listed} now={now} />

it("enquanto grava, a faixa diz desde quando e para a gravação", async () => {
  api.getSessionRecording.mockResolvedValue(state({ current: live }))
  renderWithQuery(strip())
  expect((await screen.findByRole("status")).textContent).toBe(
    "Gravando esta sessão desde 13:50. Só você pode ver a gravação."
  )
  api.getSessionRecording.mockResolvedValue(state({ last: recording() }))
  await userEvent.click(screen.getByRole("button", { name: "Parar de gravar" }))
  expect(api.stopRecording).toHaveBeenCalledWith("sbx-1", "fix")
  await waitFor(() => expect(screen.queryByRole("status")).toBeNull())
  expect(toast.success).toHaveBeenCalledWith("A gravação parou", expect.anything())
})

it("avisa por que a gravação parou sozinha", async () => {
  api.getSessionRecording.mockResolvedValue(state({ current: live }))
  const { client } = renderWithQuery(strip())
  await screen.findByRole("status")
  api.getSessionRecording.mockResolvedValue(state({ last: recording({ end: "session_full" }) }))
  await act(() => client.invalidateQueries())
  await waitFor(() => expect(toast.warning).toHaveBeenCalled())
  expect(toast.warning.mock.calls[0][1].description).toContain("chegou ao tamanho máximo")
})

it("a lista de sessões basta para mostrar a faixa, mesmo sem a outra resposta", async () => {
  api.getSessionRecording.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(strip(true))
  expect(await screen.findByText("Gravando esta sessão")).toBeTruthy()
})

it("sem gravação, nada aparece, e uma começada em outra janela é percebida", async () => {
  const { rerender } = renderWithQuery(strip())
  await waitFor(() => expect(api.getSessionRecording).toHaveBeenCalledOnce())
  expect(screen.queryByRole("status")).toBeNull()
  api.getSessionRecording.mockResolvedValue(state({ current: live }))
  rerender(strip(true))
  expect(await screen.findByRole("status")).toBeTruthy()
})

const popover = (s: SessionRecording) => <RecordPopover ref={null} sandboxId="sbx-1" session="fix" state={s} />

it("antes de gravar, diz o que fica guardado e por quanto tempo", async () => {
  renderWithQuery(popover(state()))
  await userEvent.click(screen.getByRole("button", { name: "Gravar" }))
  const panel = await screen.findByRole("dialog", { name: "Gravar a sessão" })
  expect(panel.textContent).toContain("As teclas não.")
  expect(panel.textContent).toContain("Some sozinha em 30 dias, e para ao chegar a 20 MB.")
  await userEvent.click(screen.getByRole("button", { name: "Começar a gravar" }))
  expect(api.startRecording).toHaveBeenCalledWith("sbx-1", "fix")
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
})

it("sem cofre, explica em vez de oferecer", async () => {
  renderWithQuery(popover(state({ available: false })))
  await userEvent.click(screen.getByRole("button", { name: "Gravar" }))
  expect(await screen.findByText(/não tem um cofre de segredos/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Começar a gravar" })).toBeNull()
})

it("lista as gravações, com o motivo do fim, e toca uma", async () => {
  api.listRecordings.mockResolvedValue([
    recording({ end: "person_full" }),
    recording({ id: "rec-2", session: "nova", recording: true, end: undefined, bytes: 0, durationMs: 0 }),
  ])
  renderWithQuery(<RecordingsSection />)
  const [first, second] = await screen.findAllByRole("listitem")
  expect(first.textContent).toContain("1:05 · 2 KB · some em 10 dias · Suas gravações ocupam todo o espaço")
  expect(second.textContent).toContain("gravando")
  // Ainda sem conteúdo: não há o que ver nem baixar.
  expect(screen.getByRole("button", { name: /Ver a gravação Loja, nova/ })).toBeDisabled()
  expect(screen.getAllByRole("link")).toHaveLength(1)
  expect(screen.getByRole("link", { name: /Baixar a gravação Loja, fix/ })).toHaveAttribute("href", "/baixar/rec-1")
  await userEvent.click(screen.getByRole("button", { name: /Ver a gravação Loja, fix/ }))
  expect(await screen.findByText("tocando rec-1")).toBeTruthy()
  const back = screen.getByRole("button", { name: "Voltar às gravações" })
  expect(back).toHaveFocus()
  await userEvent.click(back)
  expect(await screen.findByRole("button", { name: /Ver a gravação Loja, fix/ })).toHaveFocus()
})

it("apaga depois de confirmar", async () => {
  renderWithQuery(<RecordingsSection />)
  await userEvent.click(await screen.findByRole("button", { name: /Apagar a gravação/ }))
  expect(api.deleteRecording).not.toHaveBeenCalled()
  api.listRecordings.mockResolvedValue([])
  await userEvent.click(await screen.findByRole("button", { name: "Apagar" }))
  expect(api.deleteRecording).toHaveBeenCalledWith("rec-1")
  expect(await screen.findByText("Nenhuma gravação")).toBeTruthy()
})
