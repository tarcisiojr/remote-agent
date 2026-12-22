import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type Suggestion } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { SuggestField } from "./suggest-field"

const { api, toast } = vi.hoisted(() => ({
  api: { listSuggestions: vi.fn(), suggest: vi.fn(), withdrawSuggestion: vi.fn() },
  toast: { error: vi.fn() },
}))
vi.mock("sonner", () => ({ toast }))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

const now = new Date("2026-12-22T14:00:00Z")
const suggestion = (p: Partial<Suggestion> = {}): Suggestion => ({
  id: "sug1",
  name: "Bia",
  text: "Sugestão de Bia: rode os testes",
  digest: "d",
  state: "pending",
  createdAt: "2026-12-22T13:58:00Z",
  expiresAt: "2026-12-22T14:28:00Z",
  ...p,
})

beforeEach(() => {
  vi.resetAllMocks()
  api.listSuggestions.mockResolvedValue([])
  api.suggest.mockResolvedValue(suggestion())
  api.withdrawSuggestion.mockResolvedValue(undefined)
})

function show() {
  renderWithQuery(<SuggestField shareId="shr1" owner="Ana" now={now} />)
  return {
    field: screen.getByRole("textbox", { name: "Sugerir um texto para o agente" }),
    button: screen.getByRole("button", { name: "Sugerir" }),
  }
}

it("Enter não envia; o botão e Ctrl ou Cmd com Enter, sim", async () => {
  const { field, button } = show()
  expect(field).toHaveAccessibleDescription(/Ana lê antes. O agente só recebe o texto se Ana aceitar/)
  await userEvent.click(button) // vazio
  await userEvent.type(field, "um{Enter}dois")
  expect(api.suggest).not.toHaveBeenCalled()
  expect(field).toHaveValue("um\ndois")
  expect(screen.getByText("7 de 2.000")).toBeTruthy()
  await userEvent.keyboard("{Control>}{Enter}{/Control}")
  expect(api.suggest).toHaveBeenLastCalledWith("shr1", "um\ndois")
  await waitFor(() => expect(field).toHaveValue(""))
  await userEvent.type(field, "x{Meta>}{Enter}{/Meta}")
  await waitFor(() => expect(field).toHaveValue(""))
  await userEvent.type(field, "y")
  await userEvent.click(button)
  await waitFor(() => expect(api.suggest).toHaveBeenLastCalledWith("shr1", "y"))
  expect(api.suggest).toHaveBeenCalledTimes(3)
})

it("recusado, o texto fica no campo com o motivo, até a pessoa mexer nele", async () => {
  api.suggest.mockRejectedValue(new ApiError(429, "too_many_suggestions", "há sugestões demais"))
  const { field, button } = show()
  await userEvent.type(field, "meu texto")
  await userEvent.click(button)
  expect(await screen.findByRole("alert")).toHaveTextContent("há sugestões demais")
  expect(field).toHaveValue("meu texto")
  expect(field).toHaveAttribute("aria-invalid", "true")
  await userEvent.type(field, "!")
  expect(screen.queryByRole("alert")).toBeNull()
})

it("o que passa do limite não sai", async () => {
  const { field, button } = show()
  await userEvent.click(field)
  await userEvent.paste("é".repeat(2001))
  expect(screen.getByText("2.001 de 2.000")).toBeTruthy()
  await userEvent.click(button)
  expect(api.suggest).not.toHaveBeenCalled()
})

it("mostra as da pessoa com a resposta, a nova primeiro, e retira a que espera", async () => {
  api.listSuggestions.mockResolvedValue([
    suggestion({ id: "a", state: "refused", createdAt: "2026-12-22T13:40:00Z", answeredAt: "2026-12-22T13:50:00Z" }),
    suggestion({ id: "b" }),
  ])
  show()
  const [first, second] = await within(await screen.findByRole("list", { name: "Suas sugestões" })).findAllByRole(
    "listitem"
  )
  expect(first).toHaveTextContent("Esperando Ana · há 2 min")
  expect(second).toHaveTextContent("Ana recusou · há 10 min")
  expect(within(second).queryByRole("button")).toBeNull()
  expect(screen.getByRole("status")).toHaveTextContent(/^Ana recusou$/)
  api.withdrawSuggestion.mockRejectedValueOnce(new Error("já foi respondida"))
  await userEvent.click(within(first).getByRole("button", { name: "Retirar" }))
  expect(api.withdrawSuggestion).toHaveBeenCalledWith("shr1", "b")
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})
