import type { ComponentProps } from "react"
import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, it, vi } from "vitest"

import type { Connection } from "@/lib/api"
import { makeSession } from "@/test/session"
import { AlertsPopover } from "./alerts-popover"

const now = new Date("2026-12-20T12:00:00Z")
const notices = { supported: true, enabled: false, blocked: false, setEnabled: vi.fn() }

function Bell(props: Partial<ComponentProps<typeof AlertsPopover>>) {
  const { sessions = [], accounts = [] } = props
  return (
    <AlertsPopover
      sessions={sessions}
      accounts={accounts}
      waiting={{ sessions: sessions.filter((s) => s.alert?.waiting).length, accounts: accounts.length }}
      now={now}
      onOpen={vi.fn()}
      onSecret={vi.fn()}
      onAccounts={vi.fn()}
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
  render(<Bell sessions={[pede, pergunta]} onSecret={onSecret} />)
  await userEvent.click(screen.getByRole("button", { name: /Alertas/ }))
  expect(await screen.findAllByRole("button", { name: /Informar o valor/ })).toHaveLength(1)
  await userEvent.click(screen.getByRole("button", { name: "Informar o valor de NPM_TOKEN" }))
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
