import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { AgentsSection, settingsWith } from "./agents-section"

const { api, toast } = vi.hoisted(() => ({
  api: { listAgents: vi.fn(), setAgents: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const claude = {
  id: "claude",
  name: "Claude Code",
  command: "claude",
  hosts: [".anthropic.com"],
  enabled: true,
  default: true,
}
const opencode = {
  id: "opencode",
  name: "OpenCode",
  command: "opencode",
  hosts: ["opencode.ai"],
  enabled: true,
  default: false,
}
const codex = {
  id: "codex",
  name: "Codex",
  command: "codex",
  hosts: ["api.openai.com"],
  enabled: false,
  default: false,
}

beforeEach(() => {
  vi.clearAllMocks()
  api.listAgents.mockResolvedValue([claude, opencode, codex])
  api.setAgents.mockResolvedValue(undefined)
})

it("monta a configuração com uma mudança", () => {
  const agents = [claude, opencode, codex]
  expect(settingsWith(agents, { enable: "codex" })).toEqual({
    enabled: ["claude", "opencode", "codex"],
    default: "claude",
  })
  expect(settingsWith(agents, { disable: "opencode" })).toEqual({ enabled: ["claude"], default: "claude" })
  expect(settingsWith(agents, { default: "opencode" })).toEqual({
    enabled: ["claude", "opencode"],
    default: "opencode",
  })
  expect(settingsWith([{ ...claude, default: false }], {})).toEqual({ enabled: ["claude"], default: "claude" })
})

it("homologa, desliga e troca o padrão", async () => {
  renderWithQuery(<AgentsSection />)
  const row = (name: string) => screen.getByText(name).closest("li")!
  await screen.findByText("OpenCode")
  expect(within(row("Claude Code")).getByText("padrão")).toBeTruthy()
  expect(within(row("Claude Code")).getByRole("switch").getAttribute("aria-disabled")).toBe("true")
  expect(within(row("Codex")).queryByRole("button", { name: "Tornar padrão" })).toBeNull()

  await userEvent.click(within(row("Codex")).getByRole("switch", { name: "Homologar Codex" }))
  await waitFor(() =>
    expect(api.setAgents).toHaveBeenLastCalledWith({ enabled: ["claude", "opencode", "codex"], default: "claude" })
  )
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Agentes salvos"))
  await userEvent.click(within(row("OpenCode")).getByRole("button", { name: "Tornar padrão" }))
  await waitFor(() =>
    expect(api.setAgents).toHaveBeenLastCalledWith({ enabled: ["claude", "opencode"], default: "opencode" })
  )
})

it("avisa quando não salva e quando não carrega", async () => {
  api.setAgents.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<AgentsSection />)
  await userEvent.click(await screen.findByRole("switch", { name: "Homologar OpenCode" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())

  api.listAgents.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<AgentsSection />)
  expect(await screen.findByText(/os agentes/)).toBeTruthy()
})
