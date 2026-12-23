import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { QueueItem, Trigger } from "@/lib/api"
import { OWNER_CAN, renderWithQuery } from "@/test/render"
import { QueueList } from "./queue-list"
import { WaitEditor } from "./wait-field"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listQueue: vi.fn(),
    cancelTask: vi.fn(),
    cancelQueue: vi.fn(),
    confirmTask: vi.fn(),
    confirmQueue: vi.fn(),
    updateTrigger: vi.fn(),
  },
  toast: { error: vi.fn(), success: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const item = (p: Partial<QueueItem>): QueueItem => ({
  id: "tsk-1",
  kind: "task",
  triggerId: "trg-1",
  triggerName: "https://git.example.com/acme/api.git",
  ownerId: "ana",
  ownerName: "Ana",
  title: "Corrige login",
  number: 7,
  url: "https://git.example.com/acme/api/-/issues/7",
  reason: "limit",
  detail: "esperando uma vaga",
  since: new Date(Date.now() - 2 * 3_600_000).toISOString(),
  deadline: "2027-01-26T12:00:00Z",
  position: 1,
  can: ["task:cancel"],
  ...p,
})

beforeEach(() => {
  vi.clearAllMocks()
  for (const fn of [api.cancelTask, api.confirmTask]) fn.mockResolvedValue(undefined)
  for (const fn of [api.cancelQueue, api.confirmQueue]) fn.mockResolvedValue({ count: 2 })
})

it("não aparece sem nada à espera", async () => {
  api.listQueue.mockResolvedValue([])
  const { container } = renderWithQuery(<QueueList />)
  await waitFor(() => expect(api.listQueue).toHaveBeenCalled())
  expect(container).toBeEmptyDOMElement()
})

it("agrupa por gatilho e diz por que e até quando cada uma espera", async () => {
  api.listQueue.mockResolvedValue([
    item({}),
    item({
      id: "rev-1",
      kind: "review",
      triggerId: "trg-2",
      triggerName: "Alertas",
      number: 48,
      title: "Cupons",
      url: "",
      position: undefined,
      deadline: undefined,
      can: [],
    }),
    item({ id: "tsk-2", number: undefined, title: "Relatório", url: undefined, position: 2 }),
    item({
      id: "fix-1",
      kind: "fix",
      number: 9,
      url: "https://github.com/acme/api/pull/9",
      title: "Frete",
      position: undefined,
      can: [],
    }),
  ])
  renderWithQuery(<QueueList />)
  const first = await screen.findByRole("region", { name: "Fila de acme/api" })
  expect(within(first).getByRole("link", { name: /#7 ?Corrige login/ })).toHaveAttribute("href", item({}).url)
  expect(within(first).getAllByText("esperando uma vaga")).toHaveLength(3)
  expect(within(first).getByText("há 2 h · 1ª do gatilho · sai da fila em 26 de janeiro")).toBeVisible()
  expect(within(first).getByText("CI do PR #9")).toBeVisible()
  const other = screen.getByRole("region", { name: "Fila de Alertas" })
  expect(within(other).getByText("Revisão do MR !48")).toBeVisible()
  // A revisão só aparece: quem a pediu a cancela no MR.
  expect(within(other).queryByRole("button")).toBeNull()
})

it("cancela uma ou todas, depois de confirmar", async () => {
  api.listQueue.mockResolvedValue([item({}), item({ id: "tsk-2", number: 8, title: "Frete", position: 2 })])
  renderWithQuery(<QueueList />)
  await userEvent.click(await screen.findByRole("button", { name: "Tirar #7 Corrige login da fila" }))
  expect(api.cancelTask).not.toHaveBeenCalled()
  await userEvent.click(await screen.findByRole("button", { name: "Tirar da fila" }))
  await waitFor(() => expect(api.cancelTask).toHaveBeenCalledWith("tsk-1"))
  await waitFor(() => expect(api.listQueue).toHaveBeenCalledTimes(2))
  await userEvent.click(await screen.findByRole("button", { name: "Tirar todas de acme/api da fila" }))
  const dialog = await screen.findByRole("alertdialog", { name: "Tirar as 2 tarefas da fila?" })
  await userEvent.click(within(dialog).getByRole("button", { name: "Tirar todas" }))
  await waitFor(() => expect(api.cancelQueue).toHaveBeenCalledWith("trg-1"))
})

it("diz que a tarefa começou antes do cancelamento, e relê a fila", async () => {
  api.listQueue.mockResolvedValueOnce([item({})]).mockResolvedValue([])
  api.cancelTask.mockRejectedValue(new Error("a tarefa já começou ou já saiu da fila"))
  renderWithQuery(<QueueList />)
  await userEvent.click(await screen.findByRole("button", { name: /^Tirar #7/ }))
  await userEvent.click(await screen.findByRole("button", { name: "Tirar da fila" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  await waitFor(() => expect(screen.queryByText("Corrige login")).toBeNull())
})

it("deixa confirmar o que voltou de um backup só a quem executa o gatilho", async () => {
  const restored = { reason: "restored" as const, detail: "voltou de um backup" }
  api.listQueue.mockResolvedValue([
    item({ ...restored, can: ["task:cancel", "trigger:run"] }),
    item({ ...restored, id: "tsk-2", number: 8, title: "Frete", can: ["task:cancel", "trigger:run"] }),
    item({ ...restored, id: "tsk-3", number: 9, title: "De outra", triggerId: "trg-2", triggerName: "Alertas" }),
  ])
  renderWithQuery(<QueueList />)
  await userEvent.click(await screen.findByRole("button", { name: "Confirmar #7 Corrige login" }))
  await waitFor(() => expect(api.confirmTask).toHaveBeenCalledWith("tsk-1"))
  await userEvent.click(screen.getByRole("button", { name: "Confirmar todas de acme/api" }))
  await waitFor(() => expect(api.confirmQueue).toHaveBeenCalledWith("trg-1"))
  expect(screen.queryByRole("button", { name: /Confirmar #9/ })).toBeNull()
})

it("avisa quando não consegue ler a fila", async () => {
  api.listQueue.mockRejectedValueOnce(new Error("fora do ar")).mockResolvedValue([item({})])
  renderWithQuery(<QueueList />)
  await userEvent.click(await screen.findByRole("button", { name: "Tentar de novo" }))
  expect(await screen.findByText("Corrige login")).toBeVisible()
})

const trigger = {
  id: "trg-1",
  provider: "gitlab",
  repoUrl: "https://git.example.com/acme/api",
  can: OWNER_CAN.trigger,
  waitDays: 1,
} as unknown as Trigger

it("muda o prazo na fila", async () => {
  api.updateTrigger.mockResolvedValue(trigger)
  renderWithQuery(<WaitEditor trigger={trigger} />)
  await userEvent.click(screen.getByRole("button", { name: /^Espera na fila até 1 dia:/ }))
  const days = await screen.findByRole("spinbutton", { name: "Dias na fila" })
  await userEvent.clear(days)
  await userEvent.type(days, "14")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { waitDays: 14 }))
})

it("só mostra o prazo a quem não edita", () => {
  renderWithQuery(<WaitEditor trigger={{ ...trigger, can: ["trigger:view"], waitDays: undefined }} />)
  expect(screen.getByText("Espera na fila até 35 dias")).toBeVisible()
  expect(screen.queryByRole("button")).toBeNull()
})
