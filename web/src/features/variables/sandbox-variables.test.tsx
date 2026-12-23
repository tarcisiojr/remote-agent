import { screen, within } from "@testing-library/react"
import { beforeEach, expect, it, vi } from "vitest"

import type { SandboxView } from "@/features/sessions/model"
import type { SandboxVariable, VariableScope } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { SandboxVariablesDialog, whyNotUsed } from "./sandbox-variables"

const { api } = vi.hoisted(() => ({ api: { getSandboxVariables: vi.fn() } }))
vi.mock("@/lib/api", () => ({ api }))

const sandbox = { id: "sbx-1", label: "Login" } as SandboxView
const show = () => renderWithQuery(<SandboxVariablesDialog sandbox={sandbox} open onOpenChange={vi.fn()} />)
const variable = (name: string, from: VariableScope, ...over: VariableScope[]): SandboxVariable => ({
  name,
  from: { scope: from },
  over: over.map((scope) => ({ scope })),
})

beforeEach(() => vi.clearAllMocks())

it("diz de onde vem cada uma e por que a outra não foi usada", async () => {
  api.getSandboxVariables.mockResolvedValue({
    items: [variable("NPM_TOKEN", "own", "team"), variable("SENTRY_DSN", "team_repo", "team")],
    teamOff: false,
    outdated: false,
  })
  show()
  const [npm, sentry] = within(await screen.findByRole("list", { name: "Variáveis da sandbox" })).getAllByRole(
    "listitem"
  )
  expect(npm.textContent).toContain("Sua, em todos os repositórios")
  expect(npm.textContent).toContain("A do time de todos os repositórios não foi usada: a sua vence a do time.")
  expect(sentry.textContent).toContain("Do time, só neste repositório")
  expect(sentry.textContent).toContain("a do repositório vence a que vale em todos.")
})

it("junta os dois motivos quando há dos dois tipos", () => {
  expect(whyNotUsed(variable("A", "own_repo", "own", "team"))).toBe(
    "A sua de todos os repositórios e a do time de todos os repositórios não foram usadas: a sua vence a do time, e a do repositório vence a que vale em todos."
  )
  expect(whyNotUsed(variable("A", "team"))).toBe("")
})

it("avisa da sandbox antiga e da regra que desliga as do time", async () => {
  api.getSandboxVariables.mockResolvedValue({ items: [], teamOff: true, outdated: true })
  show()
  expect(await screen.findByText(/crie uma sandbox nova/)).toBeTruthy()
  expect(screen.getByText(/desligadas nas regras de segurança/)).toBeTruthy()
  expect(screen.getByText(/Nenhuma variável sua ou do time/)).toBeTruthy()
})

it("mostra o erro ao ler", async () => {
  api.getSandboxVariables.mockRejectedValue(new Error("fora do ar"))
  show()
  expect(await screen.findByText(/as variáveis da sandbox/)).toBeTruthy()
})
