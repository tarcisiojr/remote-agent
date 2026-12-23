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
    printThumbUrl: vi.fn(),
    getPrintTargets: vi.fn(),
    publishPrint: vi.fn(),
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
  api.printThumbUrl.mockImplementation((p: { id: string }) => `/api/prints/${p.id}/thumbnail`)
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
  posts: [],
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

const targets = (over: object = {}) => ({
  change: "MR",
  server: "GitLab",
  project: "acme/loja",
  audience: "project",
  account: "ana",
  targets: [
    { number: 9, ref: "!9", title: "Muda a loja", url: "https://gitlab.com/acme/loja/-/merge_requests/9", branch: "a" },
    { number: 7, ref: "!7", title: "Outro", url: "https://gitlab.com/acme/loja/-/merge_requests/7", branch: "b" },
  ],
  ...over,
})

const openPublish = async (data: object, shown: object = print()) => {
  api.getChanges.mockResolvedValue(changes())
  api.listPrints.mockResolvedValue([shown])
  api.getPrintTargets.mockResolvedValue(data)
  await openSheet()
  await userEvent.click(await screen.findByRole("tab", { name: /Prints/ }))
  await userEvent.click(screen.getByRole("button", { name: /Entrar/ }))
  await userEvent.click(screen.getByRole("button", { name: "Publicar" }))
}

it("a lista usa a miniatura, e o print aberto, a imagem inteira", async () => {
  await openPublish(targets())
  expect(screen.getByRole("img", { name: /Print de/ }).getAttribute("src")).toBe("/api/prints/prt-1")
  await userEvent.click(screen.getByRole("button", { name: "Voltar aos prints" }))
  expect(document.querySelector("li img")?.getAttribute("src")).toBe("/api/prints/prt-1/thumbnail")
})

it("publica no MR escolhido, dizendo quem vê a imagem", async () => {
  api.publishPrint.mockResolvedValue({ ref: "!7" })
  await openPublish(targets({ audience: "public", teamAccount: true }))
  expect(await screen.findByText(/qualquer pessoa na internet vê a imagem/)).toBeTruthy()
  expect(screen.getByText(/do time, dizendo que foi a seu pedido/)).toBeTruthy()
  expect(screen.getByText(/não o tira do GitLab/)).toBeTruthy()
  await userEvent.click(screen.getByRole("combobox", { name: "MR que recebe o print" }))
  await userEvent.click(await screen.findByRole("option", { name: "!7 Outro" }))
  const alt = screen.getByLabelText("Descrição da imagem")
  await userEvent.clear(alt)
  await userEvent.type(alt, " A tela nova ")
  await userEvent.click(screen.getByRole("button", { name: "Publicar em !7" }))
  await waitFor(() =>
    expect(api.publishPrint).toHaveBeenCalledWith(expect.objectContaining({ id: "prt-1" }), {
      number: 7,
      alt: "A tela nova",
      audience: "public",
    })
  )
  await waitFor(() => expect(screen.queryByRole("region", { name: "Publicar este print" })).toBeNull())
  expect(screen.getByRole("button", { name: "Publicar" })).toHaveFocus()
})

it("na recusa, continua na tela e relê onde ele pode sair", async () => {
  api.publishPrint.mockRejectedValue(new Error("quem pode ver a imagem mudou"))
  await openPublish(targets())
  await userEvent.click(await screen.findByRole("button", { name: "Publicar em !9" }))
  await waitFor(() => expect(api.getPrintTargets).toHaveBeenCalledTimes(2))
  expect(screen.getByRole("region", { name: "Publicar este print" })).toBeTruthy()
})

it.each([
  [
    "o servidor não aceita imagens",
    { targets: [], unavailable: "o GitHub não tem uma API" },
    /Aqui não dá para publicar/,
  ],
  ["não há MR aberto", { ...targets(), targets: [] }, /Nenhum MR aberto nesta sandbox/],
])("quando %s, diz por quê", async (_, data, text) => {
  await openPublish(data)
  expect(await screen.findByText(text)).toBeTruthy()
  expect(screen.queryByRole("button", { name: /Publicar em/ })).toBeNull()
})

it("diz onde o print já está e que apagá-lo aqui não o tira de lá", async () => {
  const posts = targets().targets.map(({ ref, url }) => ({
    ref,
    url,
    byAgent: ref === "!9",
    createdAt: new Date().toISOString(),
  }))
  await openPublish(targets(), print({ posts }))
  expect(await screen.findByText(/já está em todos os MRs abertos/)).toBeTruthy()
  expect(screen.getByRole("link", { name: /Publicado em !9 pelo agente/ }).getAttribute("href")).toBe(posts[0].url)
  await userEvent.click(screen.getByRole("button", { name: "Apagar print" }))
  expect(await screen.findByText(/continua no servidor de código, em !9, !7/)).toBeTruthy()
})

it("diz quando não foi possível saber onde ele pode sair", async () => {
  api.getPrintTargets.mockRejectedValue(new Error("fora do ar"))
  api.getChanges.mockResolvedValue(changes())
  api.listPrints.mockResolvedValue([print()])
  await openSheet()
  await userEvent.click(await screen.findByRole("tab", { name: /Prints/ }))
  await userEvent.click(screen.getByRole("button", { name: /Entrar/ }))
  await userEvent.click(screen.getByRole("button", { name: "Publicar" }))
  expect(await screen.findByText(/Não foi possível carregar onde ele pode sair: fora do ar/)).toBeTruthy()
})
