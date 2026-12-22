import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Task } from "@/lib/api"
import { OWNER_CAN, renderWithQuery } from "@/test/render"
import { AutomationSection } from "./automation-section"

const { api } = vi.hoisted(() => ({
  api: {
    getGitLab: vi.fn(),
    getGitHub: vi.fn(),
    listTriggers: vi.fn(),
    listBlueprints: vi.fn(),
    listSchedules: vi.fn(),
    listTasks: vi.fn(),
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

const off = { configured: false, baseUrl: "", username: "" }

beforeEach(() => {
  vi.clearAllMocks()
  api.getGitLab.mockResolvedValue(off)
  api.getGitHub.mockResolvedValue(off)
  api.listTriggers.mockResolvedValue([])
  api.listBlueprints.mockResolvedValue([])
  api.listSchedules.mockResolvedValue([])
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
  const onOpenScm = vi.fn()
  const onOpenSession = vi.fn()
  renderWithQuery(<AutomationSection onOpenScm={onOpenScm} onOpenSession={onOpenSession} />)
  await userEvent.click(await screen.findByRole("button", { name: "Conectar GitHub" }))
  expect(onOpenScm).toHaveBeenCalledWith("github")

  expect(await screen.findByRole("link", { name: /dono\/api#7/ })).toBeTruthy()
  expect(screen.getByText("sem cota")).toBeTruthy()
  expect(screen.getByText("grafana")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Acompanhar" }))
  expect(onOpenSession).toHaveBeenCalledWith("sbx-1", "issue-7")
})

it("orienta quando não há tarefas e avisa quando não consegue lê-las", async () => {
  api.getGitLab.mockResolvedValue({ configured: true, baseUrl: "https://gitlab.com", username: "ana" })
  api.listTasks.mockResolvedValueOnce({ items: [], nextCursor: null })
  const view = renderWithQuery(<AutomationSection onOpenScm={vi.fn()} onOpenSession={vi.fn()} />)
  expect(await screen.findByText(/Nenhuma tarefa ainda/)).toBeTruthy()
  expect(screen.queryByText(/Conecte o GitLab ou o GitHub/)).toBeNull()
  view.unmount()
  api.listTasks.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<AutomationSection onOpenScm={vi.fn()} onOpenSession={vi.fn()} />)
  await waitFor(() => expect(screen.getByText("Não foi possível carregar as tarefas: fora do ar")).toBeTruthy())
})

it("não oferece acompanhar a tarefa de outra pessoa", async () => {
  api.listTasks.mockResolvedValue({ items: [task({ can: ["task:view"] })], nextCursor: null })
  renderWithQuery(<AutomationSection onOpenScm={vi.fn()} onOpenSession={vi.fn()} />)
  expect(await screen.findByText("Corrige login")).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Acompanhar" })).toBeNull()
})
