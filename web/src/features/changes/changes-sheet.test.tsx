import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { ChangesSheet } from "./changes-sheet"

const { api } = vi.hoisted(() => ({
  api: {
    getChanges: vi.fn(),
    getFileDiff: vi.fn(),
    getWork: vi.fn(),
    listPrints: vi.fn(),
    printUrl: vi.fn(),
    deletePrint: vi.fn(),
  },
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
  api.listPrints.mockResolvedValue([])
  api.printUrl.mockImplementation((p: { id: string }) => `/api/prints/${p.id}`)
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

const print = (p: object = {}) => ({
  id: "prt-1",
  sandboxId: "sbx-1",
  session: "principal",
  url: "http://localhost:3000/login",
  title: "<b>Entrar</b>",
  mediaType: "image/jpeg",
  width: 1280,
  height: 720,
  createdAt: "2026-12-20T11:50:00Z",
  ...p,
})

it("sem prints, não fala do navegador", async () => {
  api.getChanges.mockResolvedValue(changes())
  await openSheet()
  await screen.findByRole("tab", { name: /Arquivos/ })
  await waitFor(() => expect(api.listPrints).toHaveBeenCalledWith("sbx-1"))
  expect(screen.queryByRole("tab", { name: /Prints/ })).toBeNull()
})

it("mostra, baixa e apaga um print, com o texto da página só como texto", async () => {
  api.getChanges.mockResolvedValue(changes())
  api.listPrints.mockResolvedValue([print(), print({ id: "prt-2", title: "", session: "" })])
  await openSheet()
  await userEvent.click(await screen.findByRole("tab", { name: "Prints 2" }))
  expect(screen.getByText("Sessão principal")).toBeTruthy()
  // Sem título, o endereço dá o nome.
  expect(screen.getAllByText("http://localhost:3000/login")).toHaveLength(3)

  await userEvent.click(screen.getByRole("button", { name: /<b>Entrar<\/b>/ }))
  expect(screen.getByRole("img", { name: "Print de <b>Entrar</b>" }).getAttribute("src")).toBe("/api/prints/prt-1")
  expect(screen.getByRole("link", { name: "Baixar" }).getAttribute("download")).toBe("print-prt-1.jpeg")
  // O endereço da página não vira link: quem o escreveu foi a página.
  expect(screen.queryByRole("link", { name: /localhost/ })).toBeNull()

  await userEvent.click(screen.getByRole("button", { name: "Voltar aos prints" }))
  await userEvent.click(await screen.findByRole("button", { name: /<b>Entrar<\/b>/ }))
  api.deletePrint.mockResolvedValue(undefined)
  api.listPrints.mockResolvedValue([])
  await userEvent.click(screen.getByRole("button", { name: "Apagar print" }))
  await userEvent.click(await screen.findByRole("button", { name: "Apagar" }))
  expect(api.deletePrint).toHaveBeenCalledWith(expect.objectContaining({ id: "prt-1" }))
  // Apagado o último, a aba continua e diz que não há mais nenhum.
  expect(await screen.findByText("Nenhum print guardado.")).toBeTruthy()
})

it("continua no print quando não dá para apagá-lo", async () => {
  api.getChanges.mockResolvedValue(changes())
  api.listPrints.mockResolvedValue([print()])
  api.deletePrint.mockRejectedValue(new Error("fora do ar"))
  await openSheet()
  await userEvent.click(await screen.findByRole("tab", { name: /Prints/ }))
  await userEvent.click(screen.getByRole("button", { name: /Entrar/ }))
  await userEvent.click(screen.getByRole("button", { name: "Apagar print" }))
  await userEvent.click(await screen.findByRole("button", { name: "Apagar" }))
  await waitFor(() => expect(api.deletePrint).toHaveBeenCalled())
  expect(screen.getByRole("img", { name: /Print de/ })).toBeTruthy()
})

it("mostra os prints também com a sandbox desligada", async () => {
  api.getChanges.mockRejectedValue(new Error("ligue a sandbox para ver as mudanças"))
  api.listPrints.mockResolvedValue([print()])
  await openSheet()
  expect(await screen.findByText(/ligue a sandbox/)).toBeTruthy()
  expect(await screen.findByRole("button", { name: /Entrar/ })).toBeTruthy()
})

it("diz quando não foi possível carregar os prints", async () => {
  api.getChanges.mockResolvedValue(changes())
  api.listPrints.mockRejectedValue(new Error("fora do ar"))
  await openSheet()
  await userEvent.click(await screen.findByRole("tab", { name: /Prints/ }))
  expect(await screen.findByText(/Não foi possível carregar os prints: fora do ar/)).toBeTruthy()
  api.listPrints.mockResolvedValue([print()])
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  expect(await screen.findByRole("button", { name: /Entrar/ })).toBeTruthy()
})
