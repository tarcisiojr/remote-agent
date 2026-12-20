import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { ThemesSection } from "./themes-section"

const { api, toast, applyThemeCss } = vi.hoisted(() => ({
  api: {
    listThemes: vi.fn(),
    installTheme: vi.fn(),
    activateTheme: vi.fn(),
    deleteTheme: vi.fn(),
    themeCssUrl: (id: string | null) => `/css/${id ?? "ativo"}`,
  },
  toast: { success: vi.fn(), error: vi.fn() },
  applyThemeCss: vi.fn(),
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))
vi.mock("@/lib/org-theme", () => ({ applyThemeCss }))

const theme = (id: string, title: string, active = false) => ({
  id,
  name: id,
  title,
  version: "1.0",
  productName: "",
  active,
  createdAt: "2026-12-01T00:00:00Z",
})

beforeEach(() => {
  vi.clearAllMocks()
  api.listThemes.mockResolvedValue([theme("t1", "Azul"), theme("t2", "Verde", true)])
  api.activateTheme.mockResolvedValue(undefined)
  api.deleteTheme.mockResolvedValue(undefined)
  applyThemeCss.mockResolvedValue(true)
})

it("mostra a prévia, ativa e volta ao padrão", async () => {
  const view = renderWithQuery(<ThemesSection />)
  const row = (await screen.findByText("Azul")).closest("li")!
  await userEvent.click(within(row).getByRole("button", { name: "Prévia" }))
  expect(applyThemeCss).toHaveBeenLastCalledWith("/css/t1")
  await userEvent.click(within(row).getByRole("button", { name: "Sair da prévia" }))
  expect(applyThemeCss).toHaveBeenLastCalledWith("/css/ativo")

  await userEvent.click(within(row).getByRole("button", { name: "Prévia" }))
  view.unmount()
  expect(applyThemeCss).toHaveBeenLastCalledWith("/css/ativo")

  renderWithQuery(<ThemesSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Ativar para todos" }))
  await waitFor(() => expect(api.activateTheme).toHaveBeenCalledWith("t1"))
  await userEvent.click(screen.getByRole("button", { name: "Voltar ao padrão" }))
  await waitFor(() => expect(api.activateTheme).toHaveBeenCalledWith(null))
})

it("avisa quando a prévia não carrega e remove um tema", async () => {
  applyThemeCss.mockResolvedValue(false)
  renderWithQuery(<ThemesSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Prévia" }))
  expect(toast.error).toHaveBeenCalledWith("Não foi possível carregar a prévia")
  await userEvent.click(screen.getByRole("button", { name: "Remover tema Azul" }))
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Remover" }))
  await waitFor(() => expect(api.deleteTheme).toHaveBeenCalledWith("t1"))
})

it("instala um tema e conta as variáveis ignoradas", async () => {
  api.listThemes.mockResolvedValue([])
  api.installTheme.mockResolvedValueOnce({ theme: theme("t3", "Roxo"), ignored: [] }).mockResolvedValueOnce({
    theme: theme("t4", "Rosa"),
    ignored: ["a", "b", "c", "d", "e", "f"],
  })
  renderWithQuery(<ThemesSection />)
  expect(await screen.findByText("ativo")).toBeTruthy()
  const input = screen.getByLabelText("Arquivo do tema")
  await userEvent.upload(input, new File(['{"name":"roxo"}'], "roxo.json", { type: "application/json" }))
  await waitFor(() => expect(api.installTheme).toHaveBeenCalledWith('{"name":"roxo"}'))
  expect(toast.success).toHaveBeenCalledWith('Tema "Roxo" instalado', {
    description: "Veja a prévia antes de ativar para todos.",
  })
  await userEvent.upload(input, new File(["{}"], "rosa.json", { type: "application/json" }))
  await waitFor(() =>
    expect(toast.success).toHaveBeenLastCalledWith('Tema "Rosa" instalado', {
      description: "Variáveis sem uso na plataforma foram ignoradas: a, b, c, d, e….",
    })
  )
  await userEvent.click(screen.getByRole("button", { name: "Instalar tema" }))
})

it("mostra o erro da instalação e da troca de tema", async () => {
  api.installTheme.mockRejectedValue(new Error("contraste insuficiente"))
  api.activateTheme.mockRejectedValue(new Error("falhou"))
  renderWithQuery(<ThemesSection />)
  await userEvent.upload(
    await screen.findByLabelText("Arquivo do tema"),
    new File(["{}"], "x.json", { type: "application/json" })
  )
  expect(await screen.findByText("contraste insuficiente")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Ativar para todos" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("avisa quando não consegue ler os temas", async () => {
  api.listThemes.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<ThemesSection />)
  expect(await screen.findByText("Não foi possível carregar os temas: fora do ar")).toBeTruthy()
})
