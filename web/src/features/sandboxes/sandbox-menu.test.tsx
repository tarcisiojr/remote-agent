import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import type { SandboxView } from "../sessions/model"
import { SandboxMenu } from "./sandbox-menu"

const { api, toast } = vi.hoisted(() => ({
  api: {
    suspendSandbox: vi.fn(),
    resumeSandbox: vi.fn(),
    deleteSandbox: vi.fn(),
    renameSandbox: vi.fn(),
    saveBlueprint: vi.fn(),
    openPreview: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const sandbox = (p: Partial<SandboxView> = {}): SandboxView => ({
  id: "sbx-abc",
  title: "Login",
  label: "Login",
  state: "running",
  connected: true,
  repoUrl: "https://github.com/dono/api",
  branch: "main",
  saveWip: false,
  sessions: [],
  ports: [],
  ...p,
})

function open(s: SandboxView, mine = false) {
  renderWithQuery(<SandboxMenu sandbox={s} mine={mine} trigger={<button>Ações</button>} />)
  return userEvent.click(screen.getByRole("button", { name: "Ações" }))
}

beforeEach(() => {
  vi.clearAllMocks()
  for (const fn of Object.values(api)) fn.mockResolvedValue(undefined)
  api.saveBlueprint.mockResolvedValue({ id: "bp-1", name: "API pronta" })
})

it("suspende e apaga depois de confirmar", async () => {
  await open(sandbox())
  expect(await screen.findByText(/github.com\/dono\/api @ main/)).toBeTruthy()
  await userEvent.click(await screen.findByRole("menuitem", { name: "Suspender" }))
  await waitFor(() => expect(api.suspendSandbox).toHaveBeenCalledWith("sbx-abc"))

  await userEvent.click(screen.getByRole("button", { name: "Ações" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Apagar sandbox" }))
  const dialog = await screen.findByRole("alertdialog")
  expect(within(dialog).getByText(/serão perdidos/)).toBeTruthy()
  await userEvent.click(within(dialog).getByRole("button", { name: "Apagar sandbox" }))
  await waitFor(() => expect(api.deleteSandbox).toHaveBeenCalledWith("sbx-abc"))
})

it("retoma uma suspensa e avisa que guarda o trabalho não commitado", async () => {
  api.resumeSandbox.mockRejectedValue(new Error("sem cota"))
  await open(sandbox({ state: "suspended", saveWip: true, repoUrl: undefined }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Retomar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  await userEvent.click(screen.getByRole("button", { name: "Ações" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Apagar sandbox" }))
  expect(await screen.findByText(/enviadas antes a um branch/)).toBeTruthy()
})

it("pede para aguardar a operação em andamento", async () => {
  await open(sandbox({ state: "provisioning" }))
  expect(await screen.findByRole("menuitem", { name: "Aguarde a operação em andamento" })).toBeTruthy()
  expect(screen.queryByRole("menuitem", { name: "Salvar como blueprint" })).toBeNull()
})

it("renomeia a sandbox", async () => {
  await open(sandbox())
  await userEvent.click(await screen.findByRole("menuitem", { name: "Renomear" }))
  const title = await screen.findByLabelText("Do que se trata")
  expect((title as HTMLInputElement).value).toBe("Login")
  await userEvent.clear(title)
  await userEvent.type(title, " Senha expirada {Enter}")
  await waitFor(() => expect(api.renameSandbox).toHaveBeenCalledWith("sbx-abc", "Senha expirada"))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
})

it("avisa quando não consegue renomear", async () => {
  api.renameSandbox.mockRejectedValue(new Error("falhou"))
  await open(sandbox())
  await userEvent.click(await screen.findByRole("menuitem", { name: "Renomear" }))
  await userEvent.click(await screen.findByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("salva o workspace como blueprint", async () => {
  api.saveBlueprint.mockRejectedValueOnce(new Error("nome em uso"))
  await open(sandbox())
  await userEvent.click(await screen.findByRole("menuitem", { name: "Salvar como blueprint" }))
  const save = await screen.findByRole("button", { name: "Salvar blueprint" })
  expect((save as HTMLButtonElement).disabled).toBe(true)
  await userEvent.type(screen.getByLabelText("Nome"), "API pronta")
  await userEvent.type(screen.getByLabelText("Descrição (opcional)"), "Com dependências")
  await userEvent.click(save)
  expect(await screen.findByText("nome em uso")).toBeTruthy()
  await userEvent.click(save)
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith('Blueprint "API pronta" salvo', expect.anything()))
  expect(api.saveBlueprint).toHaveBeenLastCalledWith("sbx-abc", "API pronta", "Com dependências")
})

it("abre no navegador as portas da sandbox de quem é dono", async () => {
  const tab = { opener: {} as unknown, location: { href: "" }, close: vi.fn() }
  const windowOpen = vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window)
  api.openPreview.mockResolvedValue({ url: "http://sbx-abc-8090.preview.localhost/" })
  await open(sandbox({ ports: [5173, 8090] }), true)
  expect(await screen.findByText("Abrir no navegador")).toBeTruthy()
  await userEvent.click(await screen.findByRole("menuitem", { name: "Porta 8090" }))
  await waitFor(() => expect(tab.location.href).toBe("http://sbx-abc-8090.preview.localhost/"))
  expect(api.openPreview).toHaveBeenCalledWith("sbx-abc", 8090)
  expect(tab.opener).toBeNull()

  api.openPreview.mockRejectedValue(new Error("porta fechada"))
  await userEvent.click(screen.getByRole("button", { name: "Ações" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Porta 5173" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(tab.close).toHaveBeenCalled()
  windowOpen.mockRestore()
})

it("sem porta aberta, diz isso", async () => {
  await open(sandbox(), true)
  expect(await screen.findByRole("menuitem", { name: "Nenhuma porta aberta" })).toBeTruthy()
})

it("não mostra as portas de quem não é dono", async () => {
  await open(sandbox({ ports: [8090] }))
  await screen.findByRole("menuitem", { name: "Renomear" })
  expect(screen.queryByText("Abrir no navegador")).toBeNull()
})

it("não mostra as portas de uma sandbox suspensa", async () => {
  await open(sandbox({ state: "suspended", ports: [8090] }), true)
  await screen.findByRole("menuitem", { name: "Renomear" })
  expect(screen.queryByText("Abrir no navegador")).toBeNull()
})
