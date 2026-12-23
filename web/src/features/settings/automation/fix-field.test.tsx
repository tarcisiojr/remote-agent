import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { TaskFix, Trigger } from "@/lib/api"
import { OWNER_CAN, renderWithQuery } from "@/test/render"
import { ChangeChecks, FixEditor } from "./fix-field"

const { api, toast } = vi.hoisted(() => ({
  api: { updateTrigger: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const trigger = {
  id: "trg-1",
  provider: "github",
  can: OWNER_CAN.trigger,
  repoUrl: "https://github.com/acme/api",
  fix: null,
} as unknown as Trigger

const fix = (over: Partial<TaskFix>): TaskFix => ({
  number: 9,
  url: "https://github.com/acme/api/pull/9",
  state: "working",
  attempts: 1,
  limit: 2,
  jobs: [],
  updatedAt: new Date().toISOString(),
  ...over,
})

beforeEach(() => {
  vi.clearAllMocks()
  api.updateTrigger.mockResolvedValue(trigger)
})

const choose = async (name: string) => {
  await userEvent.click(screen.getByRole("combobox", { name: "Corrigir o CI" }))
  await userEvent.click(await screen.findByRole("option", { name }))
}
const save = () => userEvent.click(screen.getByRole("button", { name: "Salvar" }))

it("liga a correção, dizendo o que falta no GitHub", async () => {
  renderWithQuery(<FixEditor trigger={trigger} />)
  await userEvent.click(screen.getByRole("button", { name: /^Não corrige o CI/ }))
  expect(screen.queryByText("Workflow runs")).toBeNull()
  await choose("Até 2 tentativas")
  expect(screen.getByText("Workflow runs")).toBeTruthy()
  expect(screen.getByText(/permissão Actions/)).toBeTruthy()
  await save()
  await waitFor(() => expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { fix: { attempts: 2 } }))
})

it("desliga a correção num gatilho do GitLab", async () => {
  renderWithQuery(<FixEditor trigger={{ ...trigger, provider: "gitlab", fix: { attempts: 1 } }} />)
  await userEvent.click(screen.getByRole("button", { name: /^Corrige o CI, até 1 tentativa/ }))
  expect(await screen.findByText("Eventos de pipeline")).toBeTruthy()
  expect(screen.queryByText(/permissão Actions/)).toBeNull()
  await choose("Não corrigir")
  await save()
  await waitFor(() => expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { fixOff: true }))
})

it("quem não edita só lê, e uma recusa aparece", async () => {
  const { unmount } = renderWithQuery(<FixEditor trigger={{ ...trigger, can: [], fix: { attempts: 3 } }} />)
  expect(screen.getByText("Corrige o CI, até 3 tentativas")).toBeTruthy()
  expect(screen.queryByRole("button")).toBeNull()
  unmount()
  api.updateTrigger.mockRejectedValue(new Error("sem permissão"))
  renderWithQuery(<FixEditor trigger={trigger} />)
  await userEvent.click(screen.getByRole("button", { name: /^Não corrige/ }))
  await save()
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("mostra a tentativa, por que parou e os jobs, sem abrir endereço que não é da web", () => {
  const jobs = [
    { id: "1", name: "test", step: "go test", url: "https://github.com/acme/api/actions/runs/1/job/1" },
    { id: "2", name: "mau", url: "javascript:alert(1)" },
  ]
  renderWithQuery(<ChangeChecks fix={fix({ state: "stopped", detail: "a mesma falha voltou", jobs })} />)
  expect(screen.getByRole("link", { name: "PR #9: a correção parou, tentativa 1 de 2" })).toBeTruthy()
  expect(screen.getByText("a mesma falha voltou")).toBeTruthy()
  expect(screen.getByRole("link", { name: "test / go test" }).getAttribute("href")).toContain("/job/1")
  expect(screen.getAllByRole("link")).toHaveLength(2)
})

it("sem falha, diz só que acompanha; encerrado, some", () => {
  const { container, rerender } = renderWithQuery(
    <ChangeChecks fix={fix({ state: "watching", attempts: 0, limit: undefined, url: undefined })} />
  )
  expect(container.textContent).toBe("MR ou PR 9: acompanhando o CI")
  rerender(<ChangeChecks fix={fix({ state: "done" })} />)
  expect(container.textContent).toBe("")
})
