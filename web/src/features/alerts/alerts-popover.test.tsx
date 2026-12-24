import type { ComponentProps } from "react"
import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, it, vi } from "vitest"

import type { Connection, OwnMcpLogin } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { makeSession } from "@/test/session"
import { AlertsPopover } from "./alerts-popover"

const { api } = vi.hoisted(() => ({ api: { getSandboxVariables: vi.fn(), freeSandboxVariable: vi.fn() } }))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

const now = new Date("2026-12-20T12:00:00Z")
const notices = { supported: true, enabled: false, blocked: false, setEnabled: vi.fn() }

function Bell(props: Partial<ComponentProps<typeof AlertsPopover>>) {
  const { sessions = [], accounts = [], logins = [] } = props
  return (
    <AlertsPopover
      sessions={sessions}
      accounts={accounts}
      logins={logins}
      waiting={{
        sessions: sessions.filter((s) => s.alert?.waiting).length,
        accounts: accounts.length,
        logins: logins.length,
      }}
      now={now}
      onOpen={vi.fn()}
      onSecret={vi.fn()}
      onAccounts={vi.fn()}
      onMcpLogins={vi.fn()}
      notices={notices}
      {...props}
    />
  )
}

it("lista as sessões que precisam da pessoa e abre uma", async () => {
  const onOpen = vi.fn()
  const erro = makeSession({
    key: "a",
    label: "deploy",
    alert: { kind: "error", text: "falhou o build", at: now, waiting: true },
  })
  const fim = makeSession({ key: "b", label: "docs", alert: { kind: "done", text: "", at: now, waiting: false } })
  render(<Bell sessions={[fim, erro, makeSession({ key: "c" })]} onOpen={onOpen} />)
  await userEvent.click(screen.getByRole("button", { name: "Alertas: 1 sessão espera você" }))
  expect(await screen.findByText("falhou o build")).toBeTruthy()
  await userEvent.click(screen.getByRole("switch"))
  expect(notices.setEnabled).toHaveBeenCalledWith(true)
  await userEvent.click(screen.getByText("deploy"))
  expect(onOpen).toHaveBeenCalledWith(erro)
})

it("conta no plural, explica quando não há nada e o bloqueio do navegador", async () => {
  const pede = (key: string) => makeSession({ key, alert: { kind: "plan", text: "", at: now, waiting: true } })
  const { rerender } = render(<Bell sessions={[pede("a"), pede("b")]} />)
  expect(screen.getByRole("button", { name: "Alertas: 2 sessões esperam você" })).toBeTruthy()
  rerender(<Bell sessions={[]} notices={{ ...notices, blocked: true }} />)
  await userEvent.click(screen.getByRole("button", { name: "Alertas" }))
  expect(await screen.findByText(/Nada por enquanto/)).toBeTruthy()
  expect(screen.getByText(/O navegador bloqueou/)).toBeTruthy()
})

it("leva ao formulário a variável que o agente pediu", async () => {
  const onSecret = vi.fn()
  const pede = makeSession({
    key: "a",
    alert: { kind: "question", text: "Pede a variável NPM_TOKEN: publicar o pacote", at: now, waiting: true },
  })
  const pergunta = makeSession({ key: "b", alert: { kind: "question", text: "Posso apagar?", at: now, waiting: true } })
  api.getSandboxVariables.mockResolvedValue({ items: [], teamOff: false, outdated: false })
  renderWithQuery(<Bell sessions={[pede, pergunta]} onSecret={onSecret} />)
  await userEvent.click(screen.getByRole("button", { name: /Alertas/ }))
  expect(await screen.findAllByRole("button", { name: /Informar o valor/ })).toHaveLength(1)
  const inform = screen.getByRole("button", { name: "Informar o valor de NPM_TOKEN" })
  await waitFor(() => expect(inform).toBeEnabled())
  await userEvent.click(inform)
  expect(onSecret).toHaveBeenCalledWith("NPM_TOKEN")
})

it("mostra a conta de código que parou e leva a ela", async () => {
  const onAccounts = vi.fn()
  const account = {
    id: "con-1",
    name: "Trabalho",
    baseUrl: "https://git.example.com",
    reconnect: "refused",
  } as Connection
  const pede = makeSession({ key: "a", alert: { kind: "plan", text: "", at: now, waiting: true } })
  const { rerender } = render(<Bell accounts={[account]} onAccounts={onAccounts} />)
  await userEvent.click(screen.getByRole("button", { name: "Alertas: 1 conta de código espera você" }))
  await userEvent.click(await screen.findByRole("button", { name: /Trabalho.*Conecte de novo em git\.example\.com/ }))
  expect(onAccounts).toHaveBeenCalled()
  rerender(<Bell sessions={[pede]} accounts={[account, { ...account, id: "con-2" }]} />)
  expect(screen.getByRole("button", { name: "Alertas: 1 sessão e 2 contas de código esperam você" })).toBeTruthy()
})

it("mostra a conexão a um servidor MCP que parou e leva a ela", async () => {
  const onMcpLogins = vi.fn()
  const login = { serverId: "m1", server: "tarefas", state: "expired" } as OwnMcpLogin
  render(<Bell logins={[login]} onMcpLogins={onMcpLogins} />)
  await userEvent.click(screen.getByRole("button", { name: "Alertas: 1 conexão MCP espera você" }))
  await userEvent.click(await screen.findByRole("button", { name: /tarefas.*O acesso venceu/ }))
  expect(onMcpLogins).toHaveBeenCalled()
})

it.each([
  ["a que a pessoa tem é liberada ali", { held: ["NPM_TOKEN"] }, "Liberar NPM_TOKEN nesta sandbox"],
  ["a que ela não tem é informada antes", {}, "Informar o valor de NPM_TOKEN"],
  ["com a regra fechada, só explica", { off: true }, null],
])("numa tarefa, %s", async (_, task, action) => {
  const onSecret = vi.fn()
  api.freeSandboxVariable.mockResolvedValue(undefined)
  api.getSandboxVariables.mockResolvedValue({
    items: [],
    task: { mode: "none", off: false, freed: [], held: [], ...task },
  })
  const alert = { kind: "question" as const, text: "Pede a variável NPM_TOKEN", at: now, waiting: true }
  renderWithQuery(<Bell sessions={[makeSession({ key: "a", sandboxId: "sbx-1", alert })]} onSecret={onSecret} />)
  await userEvent.click(screen.getByRole("button", { name: /Alertas/ }))
  if (!action) {
    expect(await screen.findByText(/As regras de segurança não deixam/)).toBeTruthy()
    return
  }
  await userEvent.click(await screen.findByRole("button", { name: action }))
  if (action.startsWith("Liberar")) expect(api.freeSandboxVariable).toHaveBeenCalledWith("sbx-1", "NPM_TOKEN")
  else expect(onSecret).toHaveBeenCalledWith("NPM_TOKEN")
})

it.each([
  ["nenhuma", { mode: "none" }, /Depois de salvar o valor, volte aqui para liberá-la: /],
  ["pelo nome", { mode: "named" }, /volte aqui para liberá-la, se ela não chegar sozinha/],
  ["todas", { mode: "all" }, null],
  ["já liberada", { mode: "none", freed: ["NPM_TOKEN"] }, null],
])("só manda voltar para liberar quando é preciso: %s", async (_, task, text) => {
  api.getSandboxVariables.mockResolvedValue({ items: [], task: { off: false, freed: [], held: [], ...task } })
  const alert = { kind: "question" as const, text: "Pede a variável NPM_TOKEN", at: now, waiting: true }
  renderWithQuery(<Bell sessions={[makeSession({ key: "a", sandboxId: "sbx-1", alert })]} />)
  await userEvent.click(screen.getByRole("button", { name: /Alertas/ }))
  await waitFor(() => expect(screen.getByRole("button", { name: "Informar o valor de NPM_TOKEN" })).toBeEnabled())
  if (text) expect(screen.getByText(text)).toBeTruthy()
  else expect(screen.queryByText(/volte aqui/)).toBeNull()
})

it("a conta parada de um time pede a confirmação da instalação", async () => {
  const onAccounts = vi.fn()
  const robot = {
    id: "con-robo",
    teamId: "team-web",
    name: "Robô da Web",
    baseUrl: "https://github.com",
    auth: "installation",
    reconnect: "suspended",
  } as Connection
  render(<Bell accounts={[robot]} onAccounts={onAccounts} />)
  await userEvent.click(screen.getByRole("button", { name: /^Alertas/ }))
  await userEvent.click(await screen.findByRole("button", { name: /Confirme a instalação do App em github\.com/ }))
  expect(onAccounts).toHaveBeenCalledWith(robot)
})
