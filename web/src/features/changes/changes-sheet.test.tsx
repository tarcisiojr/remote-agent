import { screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { ChangesSheet } from "./changes-sheet"

const { api } = vi.hoisted(() => ({
  api: { getChanges: vi.fn(), getFileDiff: vi.fn(), getWork: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))

const now = new Date("2026-12-20T12:00:00Z")

const changes = (p: object = {}) => ({
  repo: true,
  branch: "feat",
  base: "origin/main",
  commits: [{ hash: "abcdef123456", at: "2026-12-20T11:00:00Z", subject: "Corrige o login" }],
  files: [
    { path: "src/a.go", status: "modified", added: 2, removed: 1 },
    { path: "img.png", status: "untracked", added: 0, removed: 0, binary: true },
  ],
  activity: [{ at: "2026-12-20T10:00:00Z", kind: "command", tool: "Bash", detail: "go test ./..." }],
  ...p,
})

beforeEach(() => {
  vi.clearAllMocks()
  api.getWork.mockResolvedValue({ links: [], activity: [] })
})

async function openSheet() {
  renderWithQuery(<ChangesSheet sandboxId="sbx-1" now={now} />)
  await userEvent.click(screen.getByRole("button", { name: /Mudanças/ }))
}

it("mostra a linha do tempo e o diff de um arquivo", async () => {
  api.getChanges.mockResolvedValue(changes())
  api.getFileDiff.mockResolvedValue({
    path: "src/a.go",
    patch: "--- a/src/a.go\n+++ b/src/a.go\n@@ -1,2 +1,3 @@\n a\n-<b>x</b>\n+c\n+d\n",
    truncated: true,
  })
  await openSheet()
  expect(await screen.findByText("Branch feat, comparada com origin/main.")).toBeTruthy()
  expect(screen.getByText("go test ./...")).toBeTruthy()
  expect(screen.getByText("Corrige o login · abcdef1")).toBeTruthy()

  await userEvent.click(screen.getByRole("tab", { name: /Arquivos/ }))
  expect(screen.getByText("binário")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: /src\/a.go/ }))
  // O diff vem da sandbox: aparece como texto, nunca como HTML.
  expect(await screen.findByText("-<b>x</b>")).toBeTruthy()
  expect(screen.getByText("O diff é grande e foi cortado.")).toBeTruthy()
  expect(api.getFileDiff).toHaveBeenCalledWith("sbx-1", "src/a.go")

  await userEvent.click(screen.getByRole("button", { name: "Voltar aos arquivos" }))
  expect(screen.getByRole("tab", { name: /Linha do tempo/ })).toBeTruthy()
  await userEvent.click(screen.getByRole("tab", { name: /Arquivos/ }))
  api.getFileDiff.mockResolvedValue({ path: "img.png", patch: "", binary: true })
  await userEvent.click(screen.getByRole("button", { name: /img.png/ }))
  expect(await screen.findByText("Arquivo binário: sem diff de texto.")).toBeTruthy()
})

it("explica quando não há repositório ou nada mudou", async () => {
  api.getChanges.mockResolvedValue(changes({ repo: false, commits: [], files: [], activity: [] }))
  await openSheet()
  expect(await screen.findByText(/não é um repositório git/)).toBeTruthy()
  expect(screen.getByText(/Nada registrado ainda/)).toBeTruthy()
  await userEvent.click(screen.getByRole("tab", { name: /Arquivos/ }))
  expect(screen.getByText("Sem repositório git.")).toBeTruthy()
})

it("lista vazia, lista cortada e só o que não foi commitado", async () => {
  api.getChanges.mockResolvedValue(changes({ base: "", branch: "", files: [], truncated: true }))
  await openSheet()
  expect(await screen.findByText("Sem branch, só o que não foi commitado.")).toBeTruthy()
  await userEvent.click(screen.getByRole("tab", { name: /Arquivos/ }))
  expect(screen.getByText("Nada mudou.")).toBeTruthy()
})

it("avisa quando a sandbox não responde", async () => {
  api.getChanges.mockRejectedValue(new Error("ligue a sandbox para ver as mudanças"))
  await openSheet()
  expect(await screen.findByText(/ligue a sandbox/)).toBeTruthy()
})
