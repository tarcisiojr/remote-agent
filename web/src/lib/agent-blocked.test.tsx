import { screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { Button } from "@/components/ui/button"
import { NewSessionPopover } from "@/features/sessions/new-session-popover"
import { TaskAgentField } from "@/features/settings/task-agent-field"
import type { Agent } from "@/lib/api"
import { renderWithQuery } from "@/test/render"

const { api } = vi.hoisted(() => ({ api: { listAgents: vi.fn(), createSession: vi.fn() } }))
vi.mock("@/lib/api", () => ({ api }))

const agent = (p: Partial<Agent>) =>
  ({
    id: "claude",
    name: "Claude Code",
    prompt: "argument",
    enabled: true,
    default: true,
    custom: false,
    ...p,
  }) as Agent
const blocked = "A imagem do agente acme foi impedida: 1 falha crítica."
const agents = [agent({}), agent({ id: "acme", name: "Acme", default: false, custom: true, blocked })]

beforeEach(() => api.listAgents.mockResolvedValue(agents))

it("na sessão nova, o agente impedido diz o motivo e onde ele ainda abre", async () => {
  renderWithQuery(<NewSessionPopover sandboxId="sbx-1" trigger={<Button>Nova</Button>} onCreated={vi.fn()} />)
  await userEvent.click(screen.getByRole("button", { name: "Nova" }))
  await userEvent.click(await screen.findByLabelText("Agente"))
  await userEvent.click(await screen.findByRole("option", { name: "Acme (impedido)" }))
  expect(await screen.findByText(`${blocked} Ele só abre nas sandboxes criadas antes disso.`)).toBeTruthy()
})

it("no gatilho, avisa que as próximas tarefas falham", () => {
  const { unmount } = renderWithQuery(<TaskAgentField id="a" agents={agents} value="acme" onChange={vi.fn()} />)
  expect(screen.getByText(`${blocked} Até lá, as próximas tarefas falham.`)).toBeTruthy()
  unmount()
  renderWithQuery(<TaskAgentField id="a" agents={agents} value="claude" onChange={vi.fn()} />)
  expect(screen.queryByText(/falham/)).toBeNull()
})
