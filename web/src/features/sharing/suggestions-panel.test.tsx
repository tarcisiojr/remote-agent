import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import type { SessionView } from "@/features/sessions/model"
import { ApiError, type Suggestion } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { makeSession } from "@/test/session"
import { SuggestionsPanel } from "./suggestions-panel"

const { api, toast, mobile } = vi.hoisted(() => ({
  api: { acceptSuggestion: vi.fn(), refuseSuggestion: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn(), dismiss: vi.fn() },
  mobile: { value: false },
}))
vi.mock("sonner", () => ({ toast }))
vi.mock("@/hooks/use-mobile", () => ({ useIsMobile: () => mobile.value }))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

const now = new Date("2026-12-22T14:00:00Z")
const bia: Suggestion = {
  id: "sug1",
  name: "Bia",
  text: "Sugestão de Bia: rode os testes",
  digest: "d1",
  state: "pending",
  createdAt: "2026-12-22T13:58:00Z",
  expiresAt: "2026-12-22T14:28:00Z",
}
const duda: Suggestion = { ...bia, id: "sug2", name: "Duda", text: "Sugestão de Duda: pare", digest: "d2" }

beforeEach(() => {
  vi.resetAllMocks()
  mobile.value = false
  api.acceptSuggestion.mockResolvedValue({ ...bia, state: "accepted", delivery: "sent" })
  api.refuseSuggestion.mockResolvedValue(undefined)
})
afterEach(() => vi.restoreAllMocks())

function show(suggestions: Suggestion[] = [bia], state: SessionView["input"] | "unknown" = "ready") {
  const onTerminal = vi.fn()
  const input = state === "unknown" ? undefined : state
  renderWithQuery(
    <SuggestionsPanel session={makeSession({ input })} suggestions={suggestions} now={now} onTerminal={onTerminal} />
  )
  return onTerminal
}

const trigger = () => screen.getByRole("button", { name: /^Sugestões \(/ })
async function open(...args: Parameters<typeof show>) {
  const onTerminal = show(...args)
  await userEvent.click(trigger())
  return { onTerminal, panel: within(await screen.findByRole("dialog", { name: "Sugestões para o agente" })) }
}

it("a chegada só avisa: o painel não abre sozinho, e o foco vai para o título", async () => {
  show([bia])
  expect(screen.queryByRole("dialog")).toBeNull()
  expect(document.body).toHaveFocus()
  expect(toast.info).toHaveBeenCalledExactlyOnceWith("Bia sugeriu um texto", expect.anything())
  toast.info.mock.calls[0][1].action.onClick()
  await screen.findByRole("dialog", { name: "Sugestões para o agente" })
  expect(toast.dismiss).toHaveBeenCalled() // cobriria os botões no celular
  await waitFor(() => expect(screen.getByRole("heading", { name: "Sugestões para o agente" })).toHaveFocus())
})

it("sem sugestões, não há botão; várias juntas dão um aviso só", () => {
  show([])
  expect(screen.queryByRole("button")).toBeNull()
  show([bia, duda])
  expect(toast.info).toHaveBeenCalledExactlyOnceWith("2 sugestões novas", expect.anything())
})

it.each([false, true])("aceita com o texto que mostrou, e volta ao terminal (celular: %s)", async (narrow) => {
  mobile.value = narrow
  const { panel, onTerminal } = await open([bia, duda])
  expect(panel.getByText("Sugestão de Bia: rode os testes")).toBeTruthy()
  expect(panel.getAllByRole("listitem").map((i) => i.textContent)).toEqual([
    expect.stringMatching(/^Bia/),
    expect.stringMatching(/^Duda/),
  ])
  const accept = panel.getByRole("button", { name: "Aceitar a sugestão de Bia" })
  expect(accept).toHaveAccessibleDescription(/tratar isto como um pedido seu, com as suas contas e permissões/)
  await userEvent.click(accept)
  expect(api.acceptSuggestion).toHaveBeenCalledExactlyOnceWith("sbx-1", "sug1", { digest: "d1", lineEmpty: false })
  await waitFor(() => expect(onTerminal).toHaveBeenCalled())
  expect(toast.success).toHaveBeenCalledWith("O agente recebeu a sugestão de Bia")
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
})

it.each([
  ["busy", /O agente está trabalhando/],
  ["waiting", /o Enter da sugestão responderia por você/],
] as const)("com o agente em %s, diz por que não aceita, e o botão continua focável", async (input, why) => {
  const { panel } = await open([bia], input)
  const accept = panel.getByRole("button", { name: "Aceitar a sugestão de Bia" })
  expect(panel.getByRole("status")).toHaveTextContent(why)
  expect(accept).toHaveAccessibleDescription(why)
  expect(accept).toHaveAttribute("aria-disabled", "true")
  accept.focus()
  expect(accept).toHaveFocus()
  await userEvent.click(accept)
  expect(api.acceptSuggestion).not.toHaveBeenCalled()
})

it("sem saber do agente, oferece copiar, e só registra se copiou", async () => {
  const user = userEvent.setup()
  const write = vi.spyOn(navigator.clipboard, "writeText").mockRejectedValueOnce(new Error("bloqueado"))
  show([bia], "unknown")
  await user.click(trigger())
  const copy = await screen.findByRole("button", { name: "Copiar a sugestão de Bia" })
  await user.click(copy)
  expect(toast.error).toHaveBeenCalledWith("O navegador não deixou copiar", expect.anything())
  expect(api.acceptSuggestion).not.toHaveBeenCalled()
  api.acceptSuggestion.mockResolvedValue({ ...bia, state: "accepted", delivery: "copied" })
  await user.click(copy)
  expect(write).toHaveBeenLastCalledWith("Sugestão de Bia: rode os testes")
  expect(api.acceptSuggestion).toHaveBeenLastCalledWith("sbx-1", "sug1", { digest: "d1", copied: true })
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Texto copiado", expect.anything()))
})

it("com um rascunho na linha, pede para confirmar que ela está vazia", async () => {
  api.acceptSuggestion.mockRejectedValueOnce(new ApiError(409, "draft", "x"))
  const { panel } = await open()
  await userEvent.click(panel.getByRole("button", { name: "Aceitar a sugestão de Bia" }))
  await waitFor(() => expect(panel.getByRole("status")).toHaveTextContent(/Se a linha já está vazia, confirme/))
  await userEvent.click(panel.getByRole("button", { name: /^A linha está vazia, enviar/ }))
  expect(api.acceptSuggestion).toHaveBeenLastCalledWith("sbx-1", "sug1", { digest: "d1", lineEmpty: true })
})

it.each([
  ["unsent", "A sugestão não foi enviada", /Confira e tecle Enter, ou apague/],
  ["unknown", "Não foi possível confirmar se chegou", /Olhe o terminal antes de repetir/],
] as const)("entrega %s: diz o que fazer", async (delivery, title, description) => {
  api.acceptSuggestion.mockResolvedValue({ ...bia, state: "accepted", delivery })
  const { panel } = await open()
  await userEvent.click(panel.getByRole("button", { name: "Aceitar a sugestão de Bia" }))
  await waitFor(() =>
    expect(toast.warning).toHaveBeenCalledWith(
      title,
      expect.objectContaining({ description: expect.stringMatching(description) })
    )
  )
})

it("recusar uma fica no painel; a última devolve o terminal; a falha aparece", async () => {
  const { panel, onTerminal } = await open([bia, duda])
  await userEvent.click(panel.getByRole("button", { name: "Recusar a sugestão de Bia" }))
  expect(api.refuseSuggestion).toHaveBeenCalledWith("sbx-1", "sug1")
  await waitFor(() => expect(panel.getByRole("heading")).toHaveFocus())
  expect(onTerminal).not.toHaveBeenCalled()
  api.refuseSuggestion.mockRejectedValue(new Error("já respondida"))
  await userEvent.click(panel.getByRole("button", { name: "Recusar a sugestão de Duda" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível recusar a sugestão", expect.anything())
  )
  api.acceptSuggestion.mockRejectedValue(new ApiError(409, "suggestion_expired", "esta sugestão venceu"))
  await userEvent.click(panel.getByRole("button", { name: "Aceitar a sugestão de Duda" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenLastCalledWith("Não foi possível aceitar a sugestão", {
      description: "esta sugestão venceu",
    })
  )
})

it("recusar a única fecha o painel, e Esc só devolve o foco ao botão", async () => {
  const { panel, onTerminal } = await open()
  await userEvent.keyboard("{Escape}")
  await waitFor(() => expect(trigger()).toHaveFocus())
  expect(onTerminal).not.toHaveBeenCalled()
  expect(panel).toBeTruthy()
  await userEvent.click(trigger())
  await userEvent.click(await screen.findByRole("button", { name: "Recusar a sugestão de Bia" }))
  await waitFor(() => expect(onTerminal).toHaveBeenCalled())
})
