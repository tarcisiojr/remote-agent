import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Memory } from "@/lib/api"
import { OWNER_CAN, TEAM_WEB, renderWithQuery } from "@/test/render"
import { MemorySection } from "./memory-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listMemories: vi.fn(),
    setMemoryEnabled: vi.fn(),
    getMemory: vi.fn(),
    createMemory: vi.fn(),
    updateMemory: vi.fn(),
    deleteMemory: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const note = (p: Partial<Memory>): Memory => ({
  id: "m1",
  repo: "",
  title: "Testes",
  summary: "Rodar com make check",
  byAgent: true,
  createdAt: "2026-12-20T10:00:00Z",
  updatedAt: "2026-12-20T10:00:00Z",
  ownerId: "ana",
  can: OWNER_CAN.memory,
  ...p,
})

const notes = [
  note({}),
  note({ id: "m2", repo: "github.com/dono/api", title: "Deploy", summary: "Via Helm", byAgent: false }),
]

beforeEach(() => {
  vi.clearAllMocks()
  api.listMemories.mockResolvedValue({ enabled: true, items: notes })
  api.getMemory.mockImplementation(async (id: string) => ({
    ...notes.find((n) => n.id === id)!,
    content: "Detalhes da nota",
  }))
  for (const fn of [api.setMemoryEnabled, api.deleteMemory]) fn.mockResolvedValue(undefined)
  api.createMemory.mockResolvedValue(note({}))
  api.updateMemory.mockResolvedValue(note({}))
})

it("agrupa as notas por repositório, busca e liga ou desliga", async () => {
  renderWithQuery(<MemorySection />)
  expect(await screen.findByText("Todos os repositórios")).toBeTruthy()
  expect(screen.getByText("github.com/dono/api")).toBeTruthy()
  await userEvent.type(screen.getByLabelText("Buscar notas"), "helm")
  expect(screen.queryByText("Testes")).toBeNull()
  await userEvent.type(screen.getByLabelText("Buscar notas"), " nada")
  expect(screen.getByText("Nenhuma nota com essas palavras.")).toBeTruthy()
  await userEvent.click(screen.getByRole("switch", { name: "Agentes usam a memória" }))
  await waitFor(() => expect(api.setMemoryEnabled).toHaveBeenCalledWith(false))
})

it("abre, edita e exclui uma nota", async () => {
  renderWithQuery(<MemorySection />)
  await userEvent.click(await screen.findByRole("button", { name: /Testes/ }))
  expect(await screen.findByText("Detalhes da nota")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Editar" }))
  const form = screen.getByRole("form", { name: "Editar Testes" })
  await userEvent.clear(within(form).getByLabelText("Título"))
  await userEvent.type(within(form).getByLabelText("Título"), "Testes rápidos")
  await userEvent.click(within(form).getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.updateMemory).toHaveBeenCalledWith("m1", {
      title: "Testes rápidos",
      summary: "Rodar com make check",
      content: "Detalhes da nota",
    })
  )
  await userEvent.click(await screen.findByRole("button", { name: "Excluir a nota Testes" }))
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Excluir" }))
  await waitFor(() => expect(api.deleteMemory).toHaveBeenCalledWith("m1"))
})

it("cria uma nota de um repositório", async () => {
  api.listMemories.mockResolvedValue({ enabled: true, items: [] })
  renderWithQuery(<MemorySection />)
  expect(await screen.findByText(/Nenhuma nota ainda/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Nova nota" }))
  const form = screen.getByRole("form", { name: "Nova nota" })
  await userEvent.type(within(form).getByLabelText("Título"), "Banco")
  await userEvent.type(within(form).getByLabelText("Resumo"), "Postgres 17")
  await userEvent.type(within(form).getByLabelText("Conteúdo"), "Use a imagem oficial.")
  await userEvent.type(within(form).getByLabelText("Repositório (opcional)"), "ftp://x")
  expect((within(form).getByRole("button", { name: "Salvar" }) as HTMLButtonElement).disabled).toBe(true)
  await userEvent.clear(within(form).getByLabelText("Repositório (opcional)"))
  await userEvent.type(within(form).getByLabelText("Repositório (opcional)"), "https://github.com/dono/api")
  await userEvent.click(within(form).getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.createMemory).toHaveBeenCalledWith({
      title: "Banco",
      summary: "Postgres 17",
      content: "Use a imagem oficial.",
      repoUrl: "https://github.com/dono/api",
    })
  )
  await waitFor(() => expect(screen.queryByRole("form", { name: "Nova nota" })).toBeNull())
})

it("orienta quando a memória está desligada e avisa erros", async () => {
  api.listMemories.mockResolvedValue({ enabled: false, items: [] })
  api.createMemory.mockRejectedValue(new Error("falhou"))
  renderWithQuery(<MemorySection />)
  expect(await screen.findByText(/Ligue a memória/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Nova nota" }))
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(screen.queryByRole("form")).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Nova nota" }))
  for (const label of ["Título", "Resumo", "Conteúdo"]) await userEvent.type(screen.getByLabelText(label), "x")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("avisa quando não consegue ler a memória ou a nota", async () => {
  api.getMemory.mockRejectedValue(new Error("sumiu"))
  renderWithQuery(<MemorySection />)
  await userEvent.click(await screen.findByRole("button", { name: /Testes/ }))
  expect(await screen.findByText("Não foi possível carregar a nota: sumiu")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  api.listMemories.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<MemorySection />)
  expect(await screen.findByText("Não foi possível carregar a memória: fora do ar")).toBeTruthy()
})

it("mostra a nota do time sem deixar mudá-la, e cria outra para ele", async () => {
  const theirs = note({
    id: "m3",
    title: "Padrão",
    ownerId: "bia",
    ownerName: "Bia",
    teamId: "team-web",
    can: ["memory:view"],
  })
  api.listMemories.mockResolvedValue({ enabled: true, items: [theirs] })
  api.getMemory.mockResolvedValue({ ...theirs, content: "Detalhes" })
  api.createMemory.mockResolvedValue(theirs)
  renderWithQuery(<MemorySection />, { teams: [TEAM_WEB] })
  await userEvent.click(await screen.findByRole("button", { name: /Padrão.*de Bia · time Web/ }))
  expect(await screen.findByText("Detalhes")).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Editar" })).toBeNull()
  expect(screen.queryByRole("button", { name: /Excluir/ })).toBeNull()

  await userEvent.click(screen.getByRole("button", { name: "Nova nota" }))
  await userEvent.type(screen.getByLabelText("Título"), "T")
  await userEvent.type(screen.getByLabelText("Resumo"), "R")
  await userEvent.type(screen.getByLabelText("Conteúdo"), "C")
  await userEvent.click(screen.getByRole("combobox", { name: "Quem vê" }))
  await userEvent.click(await screen.findByRole("option", { name: "Time Web" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.createMemory).toHaveBeenCalledWith(expect.objectContaining({ teamId: "team-web" })))
})

it("duplica uma nota com o repositório dela", async () => {
  renderWithQuery(<MemorySection />)
  await userEvent.click(await screen.findByRole("button", { name: /^Deploy/ }))
  await userEvent.click(await screen.findByRole("button", { name: "Duplicar Deploy" }))
  const form = within(screen.getByRole("form", { name: "Duplicar Deploy" }))
  expect(form.getByLabelText("Título")).toHaveFocus()
  await userEvent.click(form.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.createMemory).toHaveBeenCalledWith({
      title: "Deploy (cópia)",
      summary: "Via Helm",
      content: "Detalhes da nota",
      repoUrl: "https://github.com/dono/api",
      teamId: undefined,
    })
  )
  expect(await screen.findByRole("button", { name: "Duplicar Deploy" })).toHaveFocus()
})
