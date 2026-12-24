import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { SandboxView } from "@/features/sessions/model"
import type { EditorAccess, SandboxEditors } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { EditorDialog } from "./editor-dialog"

const { api, toast } = vi.hoisted(() => ({
  api: { getSandboxEditors: vi.fn(), createEditorCode: vi.fn(), endEditor: vi.fn(), listEditorDownloads: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const sandbox = {
  id: "sbx-1",
  label: "Login",
  state: "running",
  connected: true,
  can: ["sandbox:editor", "sandbox:open"],
} as unknown as SandboxView
const access = (id: string, p: Partial<EditorAccess> = {}): EditorAccess => ({
  id,
  device: "darwin/arm64",
  startedAt: "2026-12-20T12:00:00Z",
  expiresAt: "2099-01-01T00:00:00Z",
  connections: 1,
  ...p,
})
const editors = (p: Partial<SandboxEditors> = {}): SandboxEditors => ({
  allowed: { value: true, origin: "organization" },
  seconds: { value: 3600, origin: "installation" },
  limit: 2,
  accesses: [],
  ...p,
})
const show = () => renderWithQuery(<EditorDialog sandbox={sandbox} open onOpenChange={vi.fn()} />)

beforeEach(() => {
  vi.clearAllMocks()
  api.getSandboxEditors.mockResolvedValue(editors())
  api.listEditorDownloads.mockResolvedValue([{ name: "ra-editor-linux-amd64", sha256: "ab".repeat(32) }])
  api.createEditorCode.mockResolvedValue({ code: "rac_abc", expiresAt: "2099-01-01T00:00:00Z" })
  api.endEditor.mockResolvedValue(undefined)
})

it("leva da instalação ao editor, e percebe quando a máquina se liga", async () => {
  const user = userEvent.setup()
  show()
  expect(await screen.findByText(/sha256sum -c/)).toBeTruthy()
  expect(screen.getByText(`~/.local/bin/ra-editor connect ${window.location.origin}`)).toBeTruthy()
  expect(screen.getByText("code --remote ssh-remote+ra-sbx-1 /home/dev/workspace")).toBeTruthy()
  expect(screen.getByRole("status")).toHaveTextContent("vale por 1 hora")

  api.createEditorCode.mockRejectedValueOnce(new Error("sandbox antiga"))
  await userEvent.click(screen.getByRole("button", { name: "Criar código" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())

  await userEvent.click(screen.getByRole("button", { name: "Criar código" }))
  expect(await screen.findByText("rac_abc")).toBeTruthy()
  await user.click(screen.getByRole("button", { name: "Copiar código" }))
  expect(await navigator.clipboard.readText()).toBe("rac_abc")

  api.getSandboxEditors.mockResolvedValue(editors({ accesses: [access("edt-1")] }))
  await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("Máquina ligada"), { timeout: 5_000 })
  expect(screen.queryByText("rac_abc")).toBeNull()
  expect(screen.getByRole("button", { name: "Ligar outra máquina" })).toBeEnabled()
})

it("um código vencido dá lugar a outro", async () => {
  api.createEditorCode.mockResolvedValue({ code: "rac_velho", expiresAt: "2020-01-01T00:00:00Z" })
  show()
  await userEvent.click(await screen.findByRole("button", { name: "Criar código" }))
  await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("O código venceu"))
  expect(screen.queryByText("rac_velho")).toBeNull()
})

it("mostra as máquinas ligadas, corta uma e respeita o limite", async () => {
  api.getSandboxEditors.mockResolvedValue(
    editors({ accesses: [access("edt-1"), access("edt-2", { device: "linux/amd64", connections: 0 })] })
  )
  show()
  expect(await screen.findByText(/^Conectado agora/)).toBeTruthy()
  expect(screen.getByText(/^Ainda não se conectou/)).toBeTruthy()
  expect(screen.getByText(/já tem 2 máquinas ligadas/)).toBeTruthy()
  expect(screen.getByRole("button", { name: "Criar código" })).toBeDisabled()
  api.getSandboxEditors.mockResolvedValue(editors({ accesses: [access("edt-1")] }))
  await userEvent.click(screen.getByRole("button", { name: "Encerrar o acesso de Linux, x86-64" }))
  expect(api.endEditor).toHaveBeenCalledWith("sbx-1", "edt-2")
  await waitFor(() => expect(screen.queryByRole("button", { name: /^Encerrar o acesso de Linux/ })).toBeNull())
})

it("com a regra desligada, diz quem a desligou", async () => {
  api.getSandboxEditors.mockResolvedValue(editors({ allowed: { value: false, origin: "team" } }))
  show()
  expect(await screen.findByText(/^O time não deixa/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Criar código" })).toBeNull()
})

it("sem os programas, ou sem resposta, diz o que fazer", async () => {
  api.listEditorDownloads.mockResolvedValue([])
  const first = show()
  expect(await screen.findByText(/não oferece o programa/)).toBeTruthy()
  first.unmount()
  api.listEditorDownloads.mockRejectedValue(new Error("fora do ar"))
  const second = show()
  expect(await screen.findByText(/fora do ar/)).toBeTruthy()
  second.unmount()
  api.getSandboxEditors.mockRejectedValue(new Error("banco parado"))
  show()
  expect(await screen.findByText(/banco parado/)).toBeTruthy()
})
