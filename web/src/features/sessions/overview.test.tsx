import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, it, vi } from "vitest"

import { makeSession } from "@/test/session"
import type { SandboxView } from "./model"
import { Overview } from "./overview"
import { OWNER_CAN } from "@/test/render"

const now = new Date("2026-12-20T12:00:00Z")

const sandbox = (sessions: SandboxView["sessions"]): SandboxView => ({
  id: "sbx-1",
  title: "Login",
  label: "Login",
  state: "running",
  connected: true,
  saveWip: false,
  sessions,
  ports: [],
  can: OWNER_CAN.sandbox,
})

const props = { loading: false, error: null, now, onOpen: vi.fn(), onRetry: vi.fn() }

it("lista primeiro as sessões que esperam a pessoa", async () => {
  const onOpen = vi.fn()
  const pede = makeSession({
    key: "a",
    label: "migra-banco",
    alert: { kind: "approval", text: "Quer rodar rm -rf build", at: now, waiting: true },
  })
  const nova = makeSession({
    key: "b",
    label: "testes",
    unseen: true,
    background: true,
    preview: ["1", "2", "3", "ok"],
  })
  const parada = makeSession({ key: "c", label: "docs", status: "idle" })
  render(<Overview {...props} sandboxes={[sandbox([parada, nova, pede])]} onOpen={onOpen} />)
  expect(screen.getByText("1 espera você · 3 sessões · 2 ativas · 1 com saída nova")).toBeTruthy()
  const rows = screen.getAllByRole("button")
  expect(rows[0].textContent).toContain("migra-banco")
  expect(screen.getByText("Quer rodar rm -rf build")).toBeTruthy()
  expect(screen.getByText("em segundo plano")).toBeTruthy()
  expect(screen.queryByText("1")).toBeNull()
  expect(screen.getByText("ok")).toBeTruthy()
  await userEvent.click(rows[0])
  expect(onOpen).toHaveBeenCalledWith(pede)
})

it("conta no singular e mostra os estados vazios", () => {
  const { rerender } = render(<Overview {...props} sandboxes={[sandbox([makeSession({ status: "idle" })])]} />)
  expect(screen.getByText("1 sessão · 0 ativas")).toBeTruthy()
  rerender(<Overview {...props} sandboxes={[sandbox([])]} />)
  expect(screen.getByText("Nenhuma sessão aberta")).toBeTruthy()
  rerender(<Overview {...props} sandboxes={[]} />)
  expect(screen.getByText("Nenhuma sandbox ainda")).toBeTruthy()
  rerender(<Overview {...props} sandboxes={[]} loading />)
  expect(screen.getByLabelText("Carregando sessões")).toBeTruthy()
})

it("avisa quando não fala com a plataforma", async () => {
  const onRetry = vi.fn()
  render(<Overview {...props} sandboxes={[]} error={new Error("rede caiu.")} onRetry={onRetry} />)
  expect(screen.getByText(/rede caiu\. A lista tenta atualizar/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Tentar agora" }))
  expect(onRetry).toHaveBeenCalled()
})
