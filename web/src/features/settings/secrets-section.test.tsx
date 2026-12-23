import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { validateVariableName } from "@/features/variables/variable-name"
import { SecretsSection } from "./secrets-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listSecrets: vi.fn(),
    putSecret: vi.fn(),
    deleteSecret: vi.fn(),
    listVariables: vi.fn(),
    putVariable: vi.fn(),
    deleteVariable: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

beforeEach(() => {
  vi.clearAllMocks()
  api.listSecrets.mockResolvedValue(["NPM_TOKEN"])
  api.putSecret.mockResolvedValue(undefined)
  api.listVariables.mockResolvedValue({ items: [], limit: 50 })
  api.putVariable.mockResolvedValue({})
  api.deleteVariable.mockResolvedValue(undefined)
  api.deleteSecret.mockResolvedValue(undefined)
})

it("valida o nome da variável", () => {
  expect(validateVariableName("")).toBeNull()
  expect(validateVariableName("API_KEY")).toBeNull()
  expect(validateVariableName("1X")).toMatch(/MAIÚSCULAS/)
})

it("salva uma variável nova com o nome em maiúsculas", async () => {
  renderWithQuery(<SecretsSection />)
  await screen.findByText("NPM_TOKEN")
  const save = screen.getByRole("button", { name: "Salvar" }) as HTMLButtonElement
  await userEvent.type(screen.getByLabelText("Nome"), "api-key")
  expect(screen.getByText(/Use MAIÚSCULAS/)).toBeTruthy()
  await userEvent.clear(screen.getByLabelText("Nome"))
  await userEvent.type(screen.getByLabelText("Nome"), "api_key")
  expect(save.disabled).toBe(true)
  await userEvent.type(screen.getByLabelText("Valor"), "segredo{Enter}")
  await waitFor(() => expect(api.putSecret).toHaveBeenCalledWith("API_KEY", "segredo"))
  expect(toast.success).toHaveBeenCalledWith("API_KEY salva")
})

it("troca o valor de uma variável e cancela com Esc", async () => {
  renderWithQuery(<SecretsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar NPM_TOKEN" }))
  await userEvent.keyboard("{Escape}")
  expect(screen.queryByLabelText(/Novo valor/)).toBeNull()

  await userEvent.click(screen.getByRole("button", { name: "Editar NPM_TOKEN" }))
  await userEvent.type(screen.getByLabelText(/Novo valor/), "outro{Enter}")
  await waitFor(() => expect(api.putSecret).toHaveBeenCalledWith("NPM_TOKEN", "outro"))
  expect(toast.success).toHaveBeenCalledWith("NPM_TOKEN atualizada", expect.anything())

  await userEvent.click(screen.getByRole("button", { name: "Editar NPM_TOKEN" }))
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(screen.queryByLabelText(/Novo valor/)).toBeNull()
})

it("remove uma variável depois de confirmar", async () => {
  renderWithQuery(<SecretsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Remover NPM_TOKEN" }))
  const dialog = await screen.findByRole("alertdialog")
  await userEvent.click(within(dialog).getByRole("button", { name: "Remover" }))
  await waitFor(() => expect(api.deleteSecret).toHaveBeenCalledWith("NPM_TOKEN"))
})

it("mostra a lista vazia e os erros", async () => {
  api.listSecrets.mockResolvedValue([])
  api.putSecret.mockRejectedValue(new Error("cofre fora do ar"))
  renderWithQuery(<SecretsSection />)
  expect(await screen.findByText("Nenhuma variável salva.")).toBeTruthy()
  await userEvent.type(screen.getByLabelText("Nome"), "X")
  await userEvent.type(screen.getByLabelText("Valor"), "y")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("avisa quando não consegue ler as variáveis", async () => {
  api.listSecrets.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<SecretsSection />)
  expect(await screen.findByText(/as variáveis/)).toBeTruthy()
})

it("abre com o nome pedido pelo agente e o valor sem a senha do navegador", async () => {
  renderWithQuery(<SecretsSection initialName="STRIPE_KEY" />)
  const value = screen.getByLabelText("Valor")
  expect((screen.getByLabelText("Nome") as HTMLInputElement).value).toBe("STRIPE_KEY")
  expect(document.activeElement).toBe(value)
  expect(value.getAttribute("autocomplete")).toBe("new-password")
  await userEvent.type(value, "sk_1{Enter}")
  await waitFor(() => expect(api.putSecret).toHaveBeenCalledWith("STRIPE_KEY", "sk_1"))
})

it("guarda e remove uma que vale num repositório só", async () => {
  const repo = "gitlab.example.com/acme/api"
  api.listVariables.mockResolvedValue({ items: [{ id: "var-1", name: "NPM_TOKEN", repo }], limit: 50 })
  renderWithQuery(<SecretsSection />)
  expect(await screen.findByText("em todos os repositórios")).toBeTruthy()
  await userEvent.type(screen.getByLabelText("Nome"), "API_KEY")
  await userEvent.type(screen.getByLabelText("Valor"), "x")
  await userEvent.type(screen.getByLabelText(/Repositório/), `${repo}{Enter}`)
  await waitFor(() => expect(api.putVariable).toHaveBeenCalledWith({ name: "API_KEY", value: "x", repo }))
  expect(api.putSecret).not.toHaveBeenCalled()

  await userEvent.click(screen.getByRole("button", { name: `Remover NPM_TOKEN em ${repo}` }))
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Remover" }))
  await waitFor(() => expect(api.deleteVariable).toHaveBeenCalledWith("var-1"))
  expect(api.deleteSecret).not.toHaveBeenCalled()
})
