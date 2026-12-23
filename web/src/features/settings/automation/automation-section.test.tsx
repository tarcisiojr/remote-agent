import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Task } from "@/lib/api"
import { account, OWNER_CAN, TEAM_WEB, renderWithQuery } from "@/test/render"
import { AutomationSection } from "./automation-section"

const { api } = vi.hoisted(() => ({
  api: {
    listConnections: vi.fn(),
    listTeamAccounts: vi.fn(),
    listTriggers: vi.fn(),
    listBlueprints: vi.fn(),
    listSchedules: vi.fn(),
    listTasks: vi.fn(),
    listQueue: vi.fn(),
  },
}))
vi.mock("@/lib/api", () => ({ api }))

const task = (p: Partial<Task>): Task => ({
  id: "tsk-1",
  sandboxId: "sbx-1",
  session: "issue-7",
  project: "dono/api",
  issueIid: 7,
  issueUrl: "https://github.com/dono/api/issues/7",
  title: "Corrige login",
  branch: "agent/issue-7",
  state: "running",
  createdAt: new Date().toISOString(),
  updatedAt: new Date().toISOString(),
  can: OWNER_CAN.task,
  ...p,
})

beforeEach(() => {
  vi.clearAllMocks()
  api.listConnections.mockResolvedValue([])
  api.listTriggers.mockResolvedValue([])
  api.listBlueprints.mockResolvedValue([])
  api.listSchedules.mockResolvedValue([])
  api.listQueue.mockResolvedValue([])
  api.listTasks.mockResolvedValue({
    items: [
      task({}),
      task({
        id: "tsk-2",
        issueIid: 0,
        issueUrl: "",
        project: "grafana",
        title: "Alerta de CPU",
        state: "failed",
        detail: "sem cota",
      }),
    ],
    nextCursor: null,
  })
})

it("pede para conectar uma conta e abre a tarefa em andamento", async () => {
  const onOpenConnections = vi.fn()
  const onOpenSession = vi.fn()
  renderWithQuery(<AutomationSection onOpenConnections={onOpenConnections} onOpenSession={onOpenSession} />)
  await userEvent.click(await screen.findByRole("button", { name: "Conectar conta" }))
  expect(onOpenConnections).toHaveBeenCalled()

  expect(await screen.findByRole("link", { name: /dono\/api#7/ })).toBeTruthy()
  expect(screen.getByText("sem cota")).toBeTruthy()
  expect(screen.getByText("grafana")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Acompanhar" }))
  expect(onOpenSession).toHaveBeenCalledWith("sbx-1", "issue-7")
})

it("diz o que a tarefa na fila espera", async () => {
  const detail = "esperando o orçamento do time: volta em 1º de janeiro, ou quando a administração aumentar"
  api.listTasks.mockResolvedValue({ items: [task({ state: "waiting", detail })], nextCursor: null })
  renderWithQuery(<AutomationSection onOpenConnections={vi.fn()} onOpenSession={vi.fn()} />)
  expect(await screen.findByText(detail)).toBeVisible()
})

it("não pede uma conta a quem já tem a do time", async () => {
  api.listTeamAccounts.mockResolvedValue({
    rules: { enabled: true, anyRepo: false },
    items: [{ ...account(), teamId: TEAM_WEB.id }],
  })
  renderWithQuery(<AutomationSection onOpenConnections={vi.fn()} onOpenSession={vi.fn()} />, { teams: [TEAM_WEB] })
  await waitFor(() => expect(api.listTeamAccounts).toHaveBeenCalled())
  await waitFor(() => expect(screen.queryByText(/Conecte uma conta de código/)).toBeNull())
})

it("orienta quando não há tarefas e avisa quando não consegue lê-las", async () => {
  api.listConnections.mockResolvedValue([account()])
  api.listTasks.mockResolvedValueOnce({ items: [], nextCursor: null })
  const view = renderWithQuery(<AutomationSection onOpenConnections={vi.fn()} onOpenSession={vi.fn()} />)
  expect(await screen.findByText(/Nenhuma tarefa ainda/)).toBeTruthy()
  expect(screen.queryByText(/Conecte uma conta de código/)).toBeNull()
  view.unmount()
  api.listTasks.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<AutomationSection onOpenConnections={vi.fn()} onOpenSession={vi.fn()} />)
  await waitFor(() => expect(screen.getByText("Não foi possível carregar as tarefas: fora do ar")).toBeTruthy())
})

it("não oferece acompanhar a tarefa de outra pessoa", async () => {
  api.listTasks.mockResolvedValue({ items: [task({ can: ["task:view"] })], nextCursor: null })
  renderWithQuery(<AutomationSection onOpenConnections={vi.fn()} onOpenSession={vi.fn()} />)
  expect(await screen.findByText("Corrige login")).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Acompanhar" })).toBeNull()
})

it("mostra em que etapa do quadro a tarefa está", async () => {
  const board = { stage: "waiting" as const, column: "Aguardando", board: "Sprint", url: "https://git.example.com/b/5" }
  api.listTasks.mockResolvedValue({
    items: [task({ board }), task({ id: "tsk-2", board: { ...board, paused: true } })],
    nextCursor: null,
  })
  renderWithQuery(<AutomationSection onOpenConnections={vi.fn()} onOpenSession={vi.fn()} />)
  const link = await screen.findByRole("link", { name: "Esperando resposta no quadro Sprint" })
  expect(link).toHaveAttribute("href", board.url)
  expect(screen.getByRole("link", { name: "Cartão fora do fluxo no quadro Sprint" })).toBeTruthy()
})

it("diz por que uma tarefa foi cancelada na fila", async () => {
  api.listTasks.mockResolvedValue({
    items: [task({ state: "canceled", detail: "a issue foi fechada enquanto a tarefa esperava" })],
    nextCursor: null,
  })
  renderWithQuery(<AutomationSection onOpenConnections={vi.fn()} onOpenSession={vi.fn()} />)
  expect(await screen.findByText("a issue foi fechada enquanto a tarefa esperava")).toBeVisible()
  expect(screen.getAllByText("cancelada").length).toBeGreaterThan(0)
})
