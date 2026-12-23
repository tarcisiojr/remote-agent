import { fireEvent, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { AuditSection } from "./audit-section"

const { api, toast } = vi.hoisted(() => ({
  api: { listAudit: vi.fn(), exportAudit: vi.fn() },
  toast: { error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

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

it("exporta o período escolhido, com os dias inteiros", async () => {
  const link = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {})
  URL.createObjectURL = vi.fn(() => "blob:x")
  URL.revokeObjectURL = vi.fn()
  api.exportAudit.mockResolvedValueOnce(new Blob(["x"])).mockRejectedValueOnce(new Error("a conexão caiu"))
  renderWithQuery(<AuditSection />, { can: ["audit:read", "audit:export"] })
  await userEvent.click(await screen.findByRole("button", { name: "Exportar" }))
  const [from, to] = [screen.getByLabelText("De"), screen.getByLabelText("Até")]
  expect(document.activeElement).toBe(from)
  fireEvent.change(from, { target: { value: "2026-03-01" } })
  fireEvent.change(to, { target: { value: "2026-03-31" } })
  await userEvent.click(screen.getByRole("combobox", { name: "Formato" }))
  await userEvent.click(await screen.findByRole("option", { name: /JSON Lines/ }))
  await userEvent.click(screen.getByRole("button", { name: "Baixar arquivo" }))
  await waitFor(() => expect(link).toHaveBeenCalledOnce())
  expect((link.mock.instances[0] as HTMLAnchorElement).download).toBe("auditoria_2026-03-01_2026-03-31.jsonl")
  expect(api.exportAudit).toHaveBeenCalledWith({
    format: "jsonl",
    from: new Date(2026, 2, 1).toISOString(),
    before: new Date(2026, 3, 1).toISOString(),
  })
  // O arquivo cortado não vira um download pela metade.
  await userEvent.click(screen.getByRole("button", { name: "Baixar arquivo" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(link).toHaveBeenCalledOnce()
  await userEvent.click(screen.getByRole("button", { name: "Fechar" }))
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Exportar" }))
})

it("não oferece exportar a quem só lê", async () => {
  renderWithQuery(<AuditSection />, { can: ["audit:read"] })
  await screen.findByText("pypi.org")
  expect(screen.queryByRole("button", { name: "Exportar" })).toBeNull()
})
