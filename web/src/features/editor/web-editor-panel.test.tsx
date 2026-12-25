import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { SandboxView } from "@/features/sessions/model"
import type { SandboxWebEditor, WebEditor } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { EditorDialog } from "./editor-dialog"
import { useOpenInEditor } from "./use-editors"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getSandboxEditors: vi.fn(),
    listEditorDownloads: vi.fn(),
    getWebEditor: vi.fn(),
    openWebEditor: vi.fn(),
    endWebEditor: vi.fn(),
  },
  toast: { error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

/** A janela pergunta a cada 2 segundos. */
const WAIT = { timeout: 5_000 }
const sandbox = (can = ["sandbox:web-editor", "sandbox:open"]) =>
  ({ id: "sbx-1", label: "Login", state: "running", connected: true, can }) as unknown as SandboxView
const state = (p: Partial<SandboxWebEditor> = {}): SandboxWebEditor => ({
  allowed: { value: true, origin: "organization" },
  seconds: { value: 28_800, origin: "installation" },
  memoryMb: { value: 2048, origin: "installation" },
  idleSeconds: 900,
  ...p,
})
const editor = (p: Partial<WebEditor>): WebEditor => ({ id: "wed-1", status: "starting", ...p })
const show = (of = sandbox()) => renderWithQuery(<EditorDialog sandbox={of} open onOpenChange={vi.fn()} />)

beforeEach(() => {
  vi.clearAllMocks()
  api.getWebEditor.mockResolvedValue(state())
  api.openWebEditor.mockResolvedValue(editor({}))
  api.endWebEditor.mockResolvedValue(undefined)
  api.listEditorDownloads.mockResolvedValue([])
})

it("inicia, espera ficar pronto, leva à outra aba e encerra dizendo por quê", async () => {
  show()
  expect(await screen.findByRole("status")).toHaveTextContent(
    "Fica aberto por até 8 horas, ocupa 2 GB de memória e se encerra depois de 15 minutos sem uso."
  )
  expect(screen.queryByRole("region", { name: "Na sua máquina" })).toBeNull()
  api.getWebEditor.mockResolvedValue(state({ editor: editor({}) }))
  await userEvent.click(screen.getByRole("button", { name: "Iniciar o editor" }))
  expect(api.openWebEditor).toHaveBeenCalledWith("sbx-1")
  await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Iniciando"), WAIT)
  expect(screen.getByRole("button", { name: "Cancelar" })).toBeEnabled()

  const ready = editor({ status: "ready", url: "/api/v1/web-editors/wed-1/open", expiresAt: "2099-01-01T00:00:00Z" })
  api.getWebEditor.mockResolvedValue(state({ editor: ready }))
  const link = await screen.findByRole("link", { name: "Abrir em outra aba" }, WAIT)
  expect(link).toHaveAttribute("href", "/api/v1/web-editors/wed-1/open")
  expect(link).toHaveAttribute("target", "_blank")
  expect(link).toHaveFocus()

  api.getWebEditor.mockResolvedValue(state({ editor: editor({ status: "ended", reason: "você o encerrou" }) }))
  await userEvent.click(screen.getByRole("button", { name: "Encerrar o editor" }))
  expect(api.endWebEditor).toHaveBeenCalledWith("sbx-1")
  await waitFor(
    () =>
      expect(screen.getByRole("status")).toHaveTextContent(
        "O editor foi encerrado: você o encerrou. O que você salvou continua no workspace."
      ),
    WAIT
  )
  expect(screen.getByRole("button", { name: "Iniciar outro editor" })).toBeEnabled()
})

it("as recusas aparecem, e nada fica pela metade", async () => {
  api.openWebEditor.mockRejectedValue(new Error("sem espaço"))
  show()
  await userEvent.click(await screen.findByRole("button", { name: "Iniciar o editor" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível abrir o editor", { description: "sem espaço" })
  )
  expect(screen.getByRole("button", { name: "Iniciar o editor" })).toBeEnabled()
})

it("desligado com ele aberto, diz por que acabou e não oferece outro", async () => {
  api.getWebEditor.mockResolvedValue(
    state({
      allowed: { value: false, origin: "team" },
      editor: editor({ status: "ended", reason: "o time não deixa abrir o editor no navegador" }),
    })
  )
  show()
  expect(await screen.findByRole("status")).toHaveTextContent("o time não deixa abrir o editor no navegador")
  expect(screen.queryByRole("button", { name: /Iniciar/ })).toBeNull()
})

it("com a sandbox suspensa, a janela aberta diz o motivo, e o botão não conta um editor em uso", async () => {
  const ready = state({ editor: editor({ status: "ready", url: "/open", expiresAt: "2099-01-01T00:00:00Z" }) })
  function Both({ of }: { of: SandboxView }) {
    const { usable, connected } = useOpenInEditor(of)
    return (
      <>
        <output>{`${usable} ${connected}`}</output>
        <EditorDialog sandbox={of} open onOpenChange={vi.fn()} />
      </>
    )
  }
  api.getWebEditor.mockResolvedValue(ready)
  const view = renderWithQuery(<Both of={sandbox()} />)
  expect(await screen.findByRole("button", { name: "Encerrar o editor" })).toBeTruthy()
  expect(view.container.querySelector("output")).toHaveTextContent("true 1")

  api.getWebEditor.mockResolvedValue(state({ editor: editor({ status: "ended", reason: "a sandbox foi suspensa" }) }))
  view.rerender(<Both of={{ ...sandbox(), state: "suspended", connected: false } as SandboxView} />)
  expect(view.container.querySelector("output")).toHaveTextContent("false 0")
  await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("a sandbox foi suspensa"), WAIT)
  expect(screen.queryByRole("button", { name: /Iniciar/ })).toBeNull()

  api.getWebEditor.mockResolvedValue(state())
  expect(await screen.findByText("Retome a sandbox para abrir um editor.", {}, WAIT)).toBeTruthy()
})

it("proibido, diz de quem é a regra; sem domínio ou imagem, diz o que falta", async () => {
  api.getWebEditor.mockResolvedValue(state({ allowed: { value: false, origin: "organization" } }))
  const off = show()
  expect(await screen.findByText(/^A organização não deixa/)).toBeTruthy()
  off.unmount()
  for (const [missing, text] of [
    ["domain", /falta o domínio de preview/],
    ["image", /falta a imagem do editor/],
  ] as const) {
    api.getWebEditor.mockResolvedValue(state({ missing }))
    const view = show()
    expect(await screen.findByText(text)).toBeTruthy()
    expect(screen.queryByRole("button", { name: /Iniciar/ })).toBeNull()
    view.unmount()
  }
})

it("com as duas formas, mostra as duas; sem resposta, tenta de novo", async () => {
  api.getSandboxEditors.mockResolvedValue({
    allowed: { value: true, origin: "organization" },
    seconds: { value: 3600, origin: "installation" },
    limit: 2,
    accesses: [],
  })
  const both = sandbox(["sandbox:web-editor", "sandbox:editor", "sandbox:open"])
  const view = show(both)
  expect(await screen.findByRole("region", { name: "No navegador" })).toBeTruthy()
  expect(screen.getByRole("region", { name: "Na sua máquina" })).toBeTruthy()
  view.unmount()

  api.getWebEditor.mockRejectedValueOnce(new Error("banco parado"))
  show(both)
  expect(await screen.findByText(/banco parado/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: /Tentar de novo/ }))
  expect(await screen.findByRole("region", { name: "No navegador" })).toBeTruthy()
})
