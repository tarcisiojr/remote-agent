import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { AuditSection } from "./audit-section"

const { api } = vi.hoisted(() => ({ api: { listAudit: vi.fn() } }))
vi.mock("@/lib/api", () => ({ api }))

const entry = (id: string, actor: string, action: string, target: string, detail?: string) => ({
  id,
  at: "2026-12-20T12:00:00Z",
  actor,
  action,
  target,
  detail,
})

beforeEach(() => {
  vi.clearAllMocks()
  api.listAudit.mockImplementation(async (cursor?: string) =>
    cursor
      ? { items: [entry("a3", "Bia", "sandbox.delete", "sbx-velha")], nextCursor: null }
      : {
          items: [
            entry("a1", "Ana", "network.allow", "pypi.org"),
            entry("a2", "Agente", "task.move", "tsk-1", "grupo/api#7 coluna=Pronto"),
          ],
          nextCursor: "c2",
        }
  )
})

it("lista, filtra e carrega as ações mais antigas", async () => {
  renderWithQuery(<AuditSection />)
  expect(await screen.findByText("pypi.org")).toBeTruthy()
  expect(screen.getByText(/grupo\/api#7 coluna=Pronto/)).toBeTruthy()

  await userEvent.type(screen.getByLabelText("Filtrar"), "cartão")
  expect(screen.queryByText("pypi.org")).toBeNull()
  expect(screen.getByText("tsk-1")).toBeTruthy()
  await userEvent.clear(screen.getByLabelText("Filtrar"))
  await userEvent.type(screen.getByLabelText("Filtrar"), "ninguém")
  expect(screen.getByText(/Nenhuma das ações carregadas/)).toBeTruthy()
  await userEvent.clear(screen.getByLabelText("Filtrar"))

  await userEvent.click(screen.getByRole("button", { name: "Ver ações mais antigas" }))
  expect(await screen.findByText("sbx-velha")).toBeTruthy()
  await waitFor(() => expect(screen.queryByRole("button", { name: "Ver ações mais antigas" })).toBeNull())
})

it("avisa quando não há ações ou quando a página seguinte falha", async () => {
  api.listAudit.mockResolvedValueOnce({ items: [], nextCursor: "c2" }).mockRejectedValueOnce(new Error("falhou"))
  renderWithQuery(<AuditSection />)
  expect(await screen.findByText("Nenhuma ação registrada ainda.")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Ver ações mais antigas" }))
  expect(await screen.findByRole("alert")).toBeTruthy()
})

it("avisa quando não consegue ler a auditoria", async () => {
  api.listAudit.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<AuditSection />)
  expect(await screen.findByText(/a auditoria/)).toBeTruthy()
})

it("diz quando o detalhe é só do dono", async () => {
  api.listAudit.mockResolvedValue({
    items: [{ ...entry("a1", "Bia", "agent.ask", "sbx-1"), detailHidden: true }],
    nextCursor: null,
  })
  renderWithQuery(<AuditSection />)
  expect(await screen.findByText(/Texto visível só para o dono/)).toBeTruthy()
})

it("diz por qual token de API a pessoa agiu", async () => {
  api.listAudit.mockResolvedValue({
    items: [
      { ...entry("a1", "Ana", "sandbox.create", "sbx-ci"), tokenName: "CI" },
      entry("a2", "Ana", "token.create", "tok-1"),
    ],
    nextCursor: null,
  })
  renderWithQuery(<AuditSection />)
  // Uma cópia para a tela larga e outra para a estreita.
  expect((await screen.findAllByText("pelo token CI")).length).toBe(2)
  expect(screen.getByText(/criou o token de API/)).toBeTruthy()
  await userEvent.type(screen.getByLabelText("Filtrar"), "ci")
  expect(screen.getByText("sbx-ci")).toBeTruthy()
})
