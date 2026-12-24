import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { render, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type SharedSession } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { SharedParts } from "./shared-parts"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getSharedChanges: vi.fn(),
    getSharedFileDiff: vi.fn(),
    listSharedAttachments: vi.fn(),
    downloadSharedAttachment: vi.fn(),
    openSharedPreview: vi.fn(),
  },
  toast: { info: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))
vi.mock("sonner", () => ({ toast }))

const now = new Date(2026, 11, 22, 14, 0)
const at = new Date(2026, 11, 22, 13, 50).toISOString()
const shared = (p: Partial<SharedSession> = {}): SharedSession => ({
  id: "shr1",
  sandboxTitle: "Loja",
  session: "fix",
  ownerName: "Ana",
  expiresAt: at,
  canSuggest: false,
  canSeeChanges: true,
  canSeeAttachments: true,
  previewUp: false,
  recording: false,
  ...p,
})

beforeEach(() => {
  vi.resetAllMocks()
  api.getSharedChanges.mockResolvedValue({
    repo: true,
    branch: "fix/a",
    base: "origin/main",
    commits: [{ hash: "abcdef1234", at, subject: "Ajusta o prazo" }],
    files: [{ path: "src/a.go", status: "modified", added: 1, removed: 0 }],
    activity: [],
  })
  api.getSharedFileDiff.mockResolvedValue({ path: "src/a.go", patch: "@@ -1 +1 @@\n+<b>novo</b>" })
  api.listSharedAttachments.mockResolvedValue([{ id: "nota.html", name: "nota.html", size: 2048, at }])
  URL.createObjectURL = vi.fn(() => "blob:anexo")
  URL.revokeObjectURL = vi.fn()
})

function show(share = shared()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const ui = (s: SharedSession) => (
    <QueryClientProvider client={client}>
      <SharedParts share={s} now={now} />
    </QueryClientProvider>
  )
  const view = render(ui(share))
  return { client, change: (p: Partial<SharedSession>) => view.rerender(ui(shared(p))), ...view }
}
const press = (name: string) => userEvent.click(screen.getByRole("button", { name }))

it("sem permissão, não há botões", () => {
  show(shared({ canSeeChanges: false, canSeeAttachments: false }))
  expect(screen.queryByRole("button")).toBeNull()
})

it("lê os arquivos, o diff como texto e os commits", async () => {
  show()
  await press("Mudanças")
  await userEvent.click(await screen.findByRole("button", { name: /src\/a\.go/ }))
  expect(api.getSharedFileDiff).toHaveBeenCalledWith("shr1", "src/a.go")
  expect(await screen.findByText(/<b>novo<\/b>/)).toBeTruthy()
  await press("Voltar aos arquivos")
  await userEvent.click(await screen.findByRole("tab", { name: /Commits/ }))
  expect(await screen.findByText("Ajusta o prazo · abcdef1")).toBeTruthy()
})

it("baixa um anexo e diz por que não deu", async () => {
  api.downloadSharedAttachment.mockResolvedValue(new Blob(["oi"]))
  const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {})
  show()
  await press("Anexos")
  expect(await screen.findByText(/2 KB/)).toBeTruthy()
  expect(screen.getByText(/Ana pode ter enviado, ou um programa da sandbox pode ter posto ali/)).toBeTruthy()
  await press("Baixar nota.html")
  await waitFor(() => expect(click).toHaveBeenCalledOnce())
  expect((click.mock.contexts[0] as HTMLAnchorElement).download).toBe("nota.html")
  api.downloadSharedAttachment.mockRejectedValue(new ApiError(0, "interrupted", "O download foi interrompido."))
  await press("Baixar nota.html")
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível baixar nota.html", {
      description: "O download foi interrompido.",
    })
  )
  click.mockRestore()
})

it("perder a permissão fecha o painel, para o download, avisa e esquece o que veio", async () => {
  let signal: AbortSignal | undefined
  api.downloadSharedAttachment.mockImplementation((_share, _id, s: AbortSignal) => {
    signal = s
    return new Promise((_, reject) => s.addEventListener("abort", () => reject(new Error("abortado"))))
  })
  const { client, change } = show()
  await press("Anexos")
  await userEvent.click(await screen.findByRole("button", { name: "Baixar nota.html" }))
  change({ canSeeAttachments: false })
  await waitFor(() => expect(screen.queryByText("nota.html")).toBeNull())
  expect(signal?.aborted).toBe(true)
  expect(toast.info).toHaveBeenCalledWith("Ana não mostra mais os anexos")
  expect(toast.error).not.toHaveBeenCalled()
  expect(client.getQueryData(queryKeys.sharedAttachments("shr1"))).toBeUndefined()
  expect(screen.getByRole("button", { name: "Mudanças" })).toBeTruthy()
})

it("uma recusa relê os convites na hora, e a falha tem nova tentativa", async () => {
  api.getSharedChanges.mockRejectedValue(new ApiError(403, "access_not_given", "o dono não abriu isto"))
  const { client } = show()
  const recheck = vi.spyOn(client, "invalidateQueries")
  await press("Mudanças")
  const panel = within(await screen.findByRole("dialog"))
  expect(await panel.findByText(/o dono não abriu isto/)).toBeTruthy()
  expect(recheck).toHaveBeenCalledWith({ queryKey: queryKeys.sharedSessions })
  expect(panel.getByRole("button", { name: "Tentar de novo" })).toBeTruthy()
})

it("sem anexos e sem commits, diz que não há", async () => {
  api.listSharedAttachments.mockResolvedValue([])
  api.getSharedChanges.mockResolvedValue({ repo: false, commits: [], files: [], activity: [] })
  show()
  await press("Anexos")
  expect(await screen.findByText("Nenhum anexo nesta sessão.")).toBeTruthy()
  await press("Fechar")
  await press("Mudanças")
  await userEvent.click(await screen.findByRole("tab", { name: /Commits/ }))
  expect(await screen.findByText("Nenhum commit ainda.")).toBeTruthy()
})

it("abre a aplicação numa aba, diz quando ela não está no ar e avisa quando o dono a fecha", async () => {
  const tab = { opener: window, location: { href: "" }, close: vi.fn() }
  const openTab = vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window)
  api.openSharedPreview.mockResolvedValue({ url: "http://shr1-3000.preview.example.com/" })
  const { change } = show(shared({ previewPort: 3000, previewUp: true }))
  await press("Abrir a aplicação")
  await waitFor(() => expect(tab.location.href).toBe("http://shr1-3000.preview.example.com/"))
  expect(tab.opener).toBeNull()
  api.openSharedPreview.mockRejectedValue(new ApiError(403, "access_not_given", "o dono não abriu isto"))
  await press("Abrir a aplicação")
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível abrir a aplicação", {
      description: "o dono não abriu isto",
    })
  )
  expect(tab.close).toHaveBeenCalled()
  change({ previewPort: 3000, previewUp: false })
  expect(screen.getByRole("status")).toHaveTextContent("A aplicação não está no ar")
  expect(screen.queryByRole("button", { name: "Abrir a aplicação" })).toBeNull()
  change({})
  expect(screen.queryByText("A aplicação não está no ar")).toBeNull()
  expect(toast.info).toHaveBeenCalledWith("Ana fechou a aplicação para você")
  openTab.mockRestore()
})
