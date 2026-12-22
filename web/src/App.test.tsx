import { useImperativeHandle, useRef } from "react"
import { fireEvent, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { App } from "@/App"
import { ThemeProvider } from "@/components/theme-provider"
import { AuthGate } from "@/features/auth/auth-gate"
import type { FocusViewProps } from "@/features/terminal/focus-view"
import { ApiError, type SandboxInfo } from "@/lib/api"
import { OWNER_CAN, renderWithQuery } from "@/test/render"

const { api } = vi.hoisted(() => ({ api: {} as Record<string, unknown> }))
vi.mock("@/lib/api", async (importOriginal) => {
  const original = await importOriginal<typeof import("@/lib/api")>()
  const { createDemoApi } = await import("@/lib/api/demo-api")
  return { ...original, isDemo: true, api: Object.assign(api, createDemoApi({ activityRate: 0 })) }
})

// O xterm não roda no jsdom: basta algo que receba o foco como ele.
vi.mock("@/features/terminal/focus-view", () => ({
  default: function FakeFocusView({ session, ref }: FocusViewProps) {
    const area = useRef<HTMLTextAreaElement>(null)
    useImperativeHandle(ref, () => ({ attach: () => {}, focusTerminal: () => area.current?.focus() }))
    return <textarea key={session?.key} ref={area} autoFocus aria-label={`terminal ${session?.name}`} />
  },
}))

const at = new Date().toISOString()
const session = (name: string, background = false) => ({
  name,
  background,
  createdAt: at,
  lastActivity: at,
  attached: 0,
  preview: [],
})
const sandboxes: SandboxInfo[] = [
  {
    id: "sbx-1",
    title: "Login",
    state: "running",
    can: OWNER_CAN.sandbox,
    sessions: [session("fix"), session("tarefa", true)],
  },
]

beforeEach(() => {
  window.history.replaceState(null, "", "/")
  api.listSandboxes = vi.fn().mockResolvedValue(sandboxes)
})

const goTo = (init = {}) =>
  fireEvent.keyDown(document.activeElement!, { key: "K", ctrlKey: true, shiftKey: true, ...init })
const palette = () => screen.queryByRole("dialog", { name: "Ir para" })

async function openTerminal() {
  renderWithQuery(
    <ThemeProvider>
      <AuthGate>
        <App />
      </AuthGate>
    </ThemeProvider>
  )
  await userEvent.click((await screen.findAllByRole("button", { name: /fix/ }))[0])
  const terminal = await screen.findByRole("textbox", { name: "terminal fix" })
  await waitFor(() => expect(terminal).toHaveFocus())
  return terminal
}

async function openPalette() {
  goTo()
  await waitFor(() => expect(screen.getByRole("combobox")).toHaveFocus())
}

it("fechar a paleta pelo atalho devolve o foco, mesmo depois de escolher um destino", async () => {
  const terminal = await openTerminal()
  await openPalette()
  await userEvent.keyboard("fix{Enter}")
  await waitFor(() => expect(palette()).toBeNull())
  expect(terminal).toHaveFocus()

  await openPalette()
  goTo()
  await waitFor(() => expect(palette()).toBeNull())
  expect(terminal).toHaveFocus()
})

it("segurar o atalho não alterna a paleta", async () => {
  await openTerminal()
  await openPalette()
  goTo({ repeat: true })
  expect(palette()).toBeTruthy()
  // Trocar de sessão continua valendo com a tecla segurada.
  goTo()
  await waitFor(() => expect(palette()).toBeNull())
  api.createSession = vi.fn().mockResolvedValue({ name: "tarefa" })
  goTo({ key: "ArrowDown", repeat: true })
  expect(await screen.findByRole("textbox", { name: "terminal tarefa" })).toBeTruthy()
})

it("com a paleta aberta, os outros atalhos não mexem na tela", async () => {
  const terminal = await openTerminal()
  await openPalette()
  goTo({ key: "O" })
  expect(terminal).toBeInTheDocument()
})

it("sessão em segundo plano que não abre devolve o foco ao terminal", async () => {
  api.createSession = vi.fn().mockRejectedValue(new ApiError(502, "unavailable", "sem conexão"))
  const terminal = await openTerminal()
  await openPalette()
  await userEvent.keyboard("tarefa{Enter}")
  await waitFor(() => expect(palette()).toBeNull())
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", "tarefa")
  await waitFor(() => expect(terminal).toHaveFocus())
})

it("mostra na lateral a sandbox sem sessão escolhida na paleta", async () => {
  api.listSandboxes = vi
    .fn()
    .mockResolvedValue([
      ...sandboxes,
      { id: "sbx-2", title: "Cobrança", state: "suspended", can: OWNER_CAN.sandbox, sessions: [] },
    ])
  await openTerminal()
  await openPalette()
  await userEvent.keyboard("cobranca{Enter}")
  await waitFor(() => expect(screen.getByRole("button", { name: /^Cobrança/ })).toHaveFocus())
})
