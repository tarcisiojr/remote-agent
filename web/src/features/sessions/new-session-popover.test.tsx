import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { NewSessionPopover } from "./new-session-popover"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listAgents: vi.fn(),
    createSession: vi.fn(),
    getSandboxBrief: vi.fn(),
    getSandboxPrompt: vi.fn(),
    listPlaybooks: vi.fn(),
    renderPlaybook: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("sonner", () => ({ toast }))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

const agent = (id: string, prompt: string) => ({ id, name: id, prompt, enabled: true, default: id === "claude" })

beforeEach(() => {
  vi.resetAllMocks()
  api.listAgents.mockResolvedValue([agent("claude", "argument"), agent("mudo", "none")])
  api.createSession.mockResolvedValue({ name: "s1" })
  api.getSandboxBrief.mockResolvedValue({ fromName: "Ana", text: "Falta o teste", createdAt: "2026-12-22T10:00:00Z" })
})

async function open(first: boolean) {
  userEvent.setup()
  const onCreated = vi.fn()
  renderWithQuery(
    <NewSessionPopover sandboxId="sbx-1" first={first} trigger={<button>Nova</button>} onCreated={onCreated} />
  )
  await userEvent.click(screen.getByRole("button", { name: "Nova" }))
  return { panel: within(await screen.findByRole("dialog", { name: "Nova sessão" })), onCreated }
}
const create = (panel: ReturnType<typeof within>) =>
  userEvent.click(panel.getByRole("button", { name: "Criar sessão" }))

it("a primeira sessão começa com o resumo recebido, e dá para ler antes", async () => {
  const { panel, onCreated } = await open(true)
  expect(await panel.findByRole("checkbox", { name: "Começar com o resumo de Ana" })).toBeChecked()
  expect(panel.queryByRole("region", { name: "Resumo de Ana" })).toBeNull()
  await userEvent.click(panel.getByRole("button", { name: "Ver resumo" }))
  expect(panel.getByRole("region", { name: "Resumo de Ana" })).toHaveTextContent("Falta o teste")
  await create(panel)
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, undefined, { withBrief: true })
  await waitFor(() => expect(onCreated).toHaveBeenCalledWith("sbx-1", "s1"))
})

it("nas seguintes, só se a pessoa pedir", async () => {
  const { panel } = await open(false)
  const box = await panel.findByRole("checkbox")
  expect(box).not.toBeChecked()
  await userEvent.click(box)
  await create(panel)
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, undefined, { withBrief: true })
})

it("o agente que não recebe mensagem fica com o texto para copiar", async () => {
  const { panel } = await open(true)
  await userEvent.click(await panel.findByLabelText("Agente"))
  await userEvent.click(await screen.findByRole("option", { name: "mudo" }))
  expect(panel.queryByRole("checkbox")).toBeNull()
  await userEvent.click(panel.getByRole("button", { name: "Copiar" }))
  await waitFor(async () => expect(await navigator.clipboard.readText()).toBe("Falta o teste"))
  await create(panel)
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, "mudo", {})
})

it("sem resumo, a sessão é como sempre", async () => {
  api.getSandboxBrief.mockResolvedValue(null)
  const { panel } = await open(true)
  await create(panel)
  expect(panel.queryByRole("checkbox")).toBeNull()
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, undefined, {})
})

it("ao criar, o foco fica para o terminal; ao desistir, volta ao botão", async () => {
  await open(false)
  await userEvent.keyboard("{Escape}")
  await waitFor(() => expect(screen.getByRole("button", { name: "Nova" })).toHaveFocus())
  await userEvent.click(screen.getByRole("button", { name: "Nova" }))
  await create(within(await screen.findByRole("dialog", { name: "Nova sessão" })))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  await new Promise((done) => setTimeout(done, 50)) // a devolução vem um passo depois
  expect(screen.getByRole("button", { name: "Nova" })).not.toHaveFocus()
})
