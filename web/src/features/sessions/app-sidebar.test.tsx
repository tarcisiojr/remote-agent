import type { ReactNode } from "react"
import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ThemeProvider } from "@/components/theme-provider"
import { SidebarProvider } from "@/components/ui/sidebar"
import { ADMIN_CAN, OWNER_CAN, renderWithQuery } from "@/test/render"
import type { Me } from "@/lib/api"
import { AppSidebar } from "./app-sidebar"
import type { SandboxView, SessionView } from "./model"

const { api } = vi.hoisted(() => ({
  api: {
    logout: vi.fn(),
    listProposals: vi.fn(),
    listSplits: vi.fn(),
    getProductName: vi.fn(),
    createSession: vi.fn(),
    listAgents: vi.fn(),
  },
}))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api, isDemo: true }))
vi.mock("@/features/sandboxes/new-sandbox-popover", () => ({ NewSandboxPopover: () => <button>Nova sandbox</button> }))

const now = new Date("2026-12-20T12:00:00Z")

const session = (p: Partial<SessionView>): SessionView => ({
  key: "sbx-1/fix",
  sandboxId: "sbx-1",
  sandboxLabel: "Login",
  name: "fix",
  label: "fix",
  background: false,
  lastActivity: new Date(now.getTime() - 60_000),
  status: "active",
  preview: [],
  attached: 0,
  unseen: true,
  recording: false,
  ...p,
})

const sandbox = (p: Partial<SandboxView>): SandboxView => ({
  id: "sbx-1",
  title: "Login",
  label: "Login",
  state: "running",
  connected: true,
  saveWip: false,
  sessions: [],
  ports: [],
  can: OWNER_CAN.sandbox,
  ...p,
})

const admin: Partial<Me> = { role: "admin", can: ADMIN_CAN }

function wrap(ui: ReactNode, me = admin) {
  return renderWithQuery(
    <ThemeProvider>
      <SidebarProvider>{ui}</SidebarProvider>
    </ThemeProvider>,
    me
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  api.listProposals.mockResolvedValue([{ id: "p1" }, { id: "p2" }])
  api.listSplits.mockResolvedValue([{ id: "spl-1", state: "proposed", parts: [] }])
  api.getProductName.mockResolvedValue("")
  api.logout.mockResolvedValue({ logoutUrl: "" })
})

it("lista as sandboxes e as sessões, e escolhe uma", async () => {
  const onSelect = vi.fn()
  const onOpenSettings = vi.fn()
  const onOpenSplits = vi.fn()
  const fix = session({})
  const pergunta = session({
    key: "sbx-1/q",
    name: "q",
    label: "q",
    background: true,
    alert: { kind: "question", text: "fez uma pergunta", at: now, waiting: true },
  })
  wrap(
    <AppSidebar
      sandboxes={[
        sandbox({ sessions: [fix, pergunta] }),
        sandbox({ id: "sbx-2", label: "sbx-2", state: "failed", connected: false, lastError: "imagem não encontrada" }),
        sandbox({ id: "sbx-3", label: "Vazia" }),
        sandbox({ id: "sbx-4", label: "Subindo", state: "provisioning", connected: false }),
      ]}
      loading={false}
      now={now}
      selectedKey="sbx-1/fix"
      onSelect={onSelect}
      onCreated={vi.fn()}
      onEnded={vi.fn()}
      onWatch={vi.fn()}
      onReceive={vi.fn()}
      onOpenSettings={onOpenSettings}
      onOpenSplits={onOpenSplits}
      splitsActive={false}
      settingsActive={false}
    />
  )
  expect(screen.getByText("Remote Agents")).toBeTruthy()
  expect(screen.getByTitle("Dados de demonstração")).toBeTruthy()
  expect(screen.getByText("imagem não encontrada")).toBeTruthy()
  expect(screen.getByText("Nenhuma sessão. Use + para criar.")).toBeTruthy()
  expect(screen.getByTitle("q (em segundo plano)")).toBeTruthy()
  expect(screen.getByText("saída nova")).toBeTruthy()
  expect(await screen.findByLabelText("2 blueprints aguardam sua aprovação")).toBeTruthy()

  await userEvent.click(screen.getByRole("button", { name: /^ativa\s?fix/ }))
  expect(onSelect).toHaveBeenCalledWith(fix)
  await userEvent.click(screen.getByRole("button", { name: /Configurações/ }))
  expect(onOpenSettings).toHaveBeenCalled()
  expect(screen.getByLabelText("1 tarefa dividida espera você")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: /Tarefas divididas/ }))
  expect(onOpenSplits).toHaveBeenCalled()
})

it("cria uma sessão pelo +", async () => {
  api.createSession.mockResolvedValue({ name: "testes" })
  api.listAgents.mockResolvedValue([{ id: "claude", name: "Claude Code", enabled: true, default: true }])
  const onCreated = vi.fn()
  wrap(
    <AppSidebar
      sandboxes={[sandbox({})]}
      loading={false}
      now={now}
      selectedKey={null}
      onSelect={vi.fn()}
      onCreated={onCreated}
      onEnded={vi.fn()}
      onWatch={vi.fn()}
      onReceive={vi.fn()}
      onOpenSettings={vi.fn()}
      onOpenSplits={vi.fn()}
      splitsActive={false}
      settingsActive
    />
  )
  await userEvent.click(screen.getByRole("button", { name: "Nova sessão em Login" }))
  const name = await screen.findByLabelText("Nova sessão em sbx-1")
  await userEvent.type(name, "-ruim")
  expect(screen.getByText(/Use letras minúsculas/)).toBeTruthy()
  await userEvent.clear(name)
  await userEvent.type(name, "Testes{Enter}")
  await waitFor(() => expect(onCreated).toHaveBeenCalledWith("sbx-1", "testes"))
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", "testes", undefined, {})
  expect(screen.queryByLabelText("Agente")).toBeNull()
})

it("escolhe o agente da sessão quando há mais de um homologado", async () => {
  api.createSession.mockResolvedValue({ name: "s2" })
  api.listAgents.mockResolvedValue([
    { id: "claude", name: "Claude Code", enabled: true, default: true },
    { id: "opencode", name: "OpenCode", enabled: true, default: false },
    { id: "codex", name: "Codex", enabled: false, default: false },
  ])
  wrap(
    <AppSidebar
      sandboxes={[sandbox({})]}
      loading={false}
      now={now}
      selectedKey={null}
      onSelect={vi.fn()}
      onCreated={vi.fn()}
      onEnded={vi.fn()}
      onWatch={vi.fn()}
      onReceive={vi.fn()}
      onOpenSettings={vi.fn()}
      onOpenSplits={vi.fn()}
      splitsActive={false}
      settingsActive
    />
  )
  await userEvent.click(screen.getByRole("button", { name: "Nova sessão em Login" }))
  expect(await screen.findByText("O do blueprint; sem ele, Claude Code.")).toBeTruthy()
  await userEvent.click(screen.getByLabelText("Agente"))
  expect(screen.queryByRole("option", { name: "Codex" })).toBeNull()
  await userEvent.click(await screen.findByRole("option", { name: "OpenCode" }))
  await userEvent.click(screen.getByRole("button", { name: "Criar sessão" }))
  await waitFor(() => expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, "opencode", {}))
})

it("mostra o carregamento, a lista vazia, troca o tema e sai", async () => {
  const assign = vi.fn()
  vi.stubGlobal("location", { ...window.location, assign })
  const first = wrap(
    <AppSidebar
      sandboxes={[]}
      loading
      now={now}
      selectedKey={null}
      onSelect={vi.fn()}
      onCreated={vi.fn()}
      onEnded={vi.fn()}
      onWatch={vi.fn()}
      onReceive={vi.fn()}
      onOpenSettings={vi.fn()}
      onOpenSplits={vi.fn()}
      splitsActive={false}
      settingsActive={false}
    />
  )
  expect(screen.queryByText(/Nenhuma sandbox ainda/)).toBeNull()
  first.unmount()
  wrap(
    <AppSidebar
      sandboxes={[]}
      loading={false}
      now={now}
      selectedKey={null}
      onSelect={vi.fn()}
      onCreated={vi.fn()}
      onEnded={vi.fn()}
      onWatch={vi.fn()}
      onReceive={vi.fn()}
      onOpenSettings={vi.fn()}
      onOpenSplits={vi.fn()}
      splitsActive={false}
      settingsActive={false}
    />
  )
  expect(screen.getByText(/Nenhuma sandbox ainda/)).toBeTruthy()
  expect(screen.getByText("ana@x.com · admin")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Tema escuro" }))
  expect(document.documentElement.classList.contains("dark")).toBe(true)
  await userEvent.click(screen.getByRole("button", { name: "Tema claro" }))
  await userEvent.click(screen.getByRole("button", { name: "Sair" }))
  await waitFor(() => expect(assign).toHaveBeenCalledWith("/"))
  vi.unstubAllGlobals()
})

it("abre a barra recolhida para mostrar a sandbox pedida", async () => {
  const onRevealed = vi.fn()
  renderWithQuery(
    <ThemeProvider>
      <SidebarProvider defaultOpen={false}>
        <AppSidebar
          sandboxes={[sandbox({ state: "suspended", connected: false })]}
          loading={false}
          now={now}
          selectedKey={null}
          onSelect={vi.fn()}
          onCreated={vi.fn()}
          onEnded={vi.fn()}
          onWatch={vi.fn()}
          onReceive={vi.fn()}
          onOpenSettings={vi.fn()}
          onOpenSplits={vi.fn()}
          splitsActive={false}
          settingsActive={false}
          reveal="sbx-1"
          onRevealed={onRevealed}
        />
      </SidebarProvider>
    </ThemeProvider>
  )
  await waitFor(() => expect(document.querySelector("[data-slot=sidebar]")).toHaveAttribute("data-state", "expanded"))
  expect(screen.getByRole("button", { name: /^Login/ })).toHaveFocus()
  expect(onRevealed).toHaveBeenCalled()
})

it("o auditor não cria sandbox, e a de outra pessoa não abre", async () => {
  const theirs = sandbox({ ownerId: "bia", ownerName: "Bia", can: ["sandbox:view"] })
  wrap(
    <AppSidebar
      sandboxes={[theirs]}
      loading={false}
      now={now}
      selectedKey={null}
      onSelect={vi.fn()}
      onCreated={vi.fn()}
      onEnded={vi.fn()}
      onWatch={vi.fn()}
      onReceive={vi.fn()}
      onOpenSettings={vi.fn()}
      onOpenSplits={vi.fn()}
      splitsActive={false}
      settingsActive={false}
    />,
    { role: "auditor", can: ["audit:read"] }
  )
  expect(screen.queryByRole("button", { name: "Nova sandbox" })).toBeNull()
  expect(screen.getByText("ana@x.com · auditor")).toBeInTheDocument()
  expect(screen.getByText("Só Bia abre as sessões desta sandbox.")).toBeInTheDocument()
  expect(screen.queryByRole("button", { name: "Nova sessão em Login" })).toBeNull()
})
