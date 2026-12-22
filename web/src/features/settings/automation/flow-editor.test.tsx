import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { BoardChoice, FlowCheck, Trigger } from "@/lib/api"
import { OWNER_CAN, policy, renderWithQuery } from "@/test/render"
import { FlowEditor } from "./flow-editor"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listBoards: vi.fn(),
    checkFlow: vi.fn(),
    setFlow: vi.fn(),
    clearFlow: vi.fn(),
    getPolicy: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const trigger = (p: Partial<Trigger> = {}) =>
  ({
    id: "trg-1",
    provider: "gitlab",
    name: "",
    can: OWNER_CAN.trigger,
    repoUrl: "https://gitlab.com/acme/api",
    flow: null,
    flowError: "",
    ...p,
  }) as Trigger

const sprint: BoardChoice = {
  id: "5",
  name: "Sprint",
  url: "https://gitlab.com/acme/api/-/boards/5",
  columns: [
    { id: "label:Fila", name: "Fila" },
    { id: "label:Fazendo", name: "Fazendo" },
    { id: "state:closed", name: "Closed" },
  ],
  suggested: { queue: "label:Fila", done: "state:closed" },
}
const support: BoardChoice = { ...sprint, id: "6", name: "Suporte", suggested: {} }
const flow = {
  boardId: "5",
  boardName: "Sprint",
  boardUrl: sprint.url,
  stages: { queue: { id: "label:Fila", name: "Fila" }, review: { id: "label:Apagada", name: "Apagada" } },
  anyMover: false,
}
const clean: FlowCheck = { problems: [], warnings: [], queued: 0, polled: false, moversAllowed: false }

beforeEach(() => {
  vi.clearAllMocks()
  api.listBoards.mockResolvedValue([sprint])
  api.checkFlow.mockResolvedValue(clean)
  api.setFlow.mockResolvedValue(trigger({ flow }))
  api.clearFlow.mockResolvedValue(trigger())
  api.getPolicy.mockResolvedValue(policy())
})

async function open(p: Partial<Trigger> = {}) {
  const user = userEvent.setup()
  renderWithQuery(<FlowEditor trigger={trigger(p)} />)
  await user.click(screen.getByRole("button", { name: /quadro.*gatilho de/i }))
  return { user, dialog: within(await screen.findByRole("dialog", { name: "Acompanhar pelo quadro" })) }
}

type User = ReturnType<typeof userEvent.setup>
async function choose(user: User, field: HTMLElement, option: string) {
  await user.click(field)
  await user.click(await screen.findByRole("option", { name: option }))
}

it("sugere as colunas, confere e só então liga", async () => {
  api.checkFlow.mockResolvedValue({ ...clean, queued: 2 })
  const { user, dialog } = await open()
  expect(await dialog.findByRole("combobox", { name: "Fila" })).toHaveTextContent("Fila")
  expect(dialog.getByRole("combobox", { name: "Concluída" })).toHaveTextContent("Closed")
  expect(dialog.getByRole("combobox", { name: "Trabalhando" })).toHaveTextContent("Não mover")
  await choose(user, dialog.getByRole("combobox", { name: "Trabalhando" }), "Fazendo")

  await user.click(dialog.getByRole("button", { name: "Conferir" }))
  const request = {
    boardId: "5",
    stages: { queue: "label:Fila", working: "label:Fazendo", done: "state:closed" },
    anyMover: false,
  }
  expect(await dialog.findByText(/Um cartão que entrar em Fila começa uma tarefa\./)).toBeInTheDocument()
  expect(api.checkFlow).toHaveBeenCalledWith("trg-1", request)
  expect(api.setFlow).not.toHaveBeenCalled()

  const start = dialog.getByRole("checkbox", { name: "Começar também os 2 cartões que já estão em Fila" })
  expect(start).not.toBeChecked()
  await user.click(start)
  await user.click(dialog.getByRole("button", { name: "Acompanhar este quadro" }))
  await waitFor(() => expect(api.setFlow).toHaveBeenCalledWith("trg-1", { ...request, startQueued: true }))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
})

it("mudar uma escolha pede nova conferência e esquece a confirmação", async () => {
  api.checkFlow.mockResolvedValue({ ...clean, queued: 1, polled: true })
  const { user, dialog } = await open({ provider: "github" })
  await user.click(await dialog.findByRole("button", { name: "Conferir" }))
  await user.click(await dialog.findByRole("checkbox", { name: "Começar também o 1 cartão que já está em Fila" }))
  expect(dialog.getByText(/em até cerca de um minuto: o GitHub não avisa/)).toBeInTheDocument()

  await choose(user, dialog.getByRole("combobox", { name: "Concluída" }), "Não mover")
  expect(dialog.queryByRole("checkbox")).toBeNull()
  await user.click(dialog.getByRole("button", { name: "Conferir" }))
  await user.click(await dialog.findByRole("button", { name: "Acompanhar este quadro" }))
  await waitFor(() =>
    expect(api.setFlow).toHaveBeenCalledWith("trg-1", {
      boardId: "5",
      stages: { queue: "label:Fila", done: "" },
      anyMover: false,
      startQueued: false,
    })
  )
})

it("com um problema, não deixa ligar; um aviso não impede", async () => {
  api.checkFlow.mockResolvedValueOnce({
    ...clean,
    problems: ["o token da conta não move cartões"],
    warnings: ["Atenção"],
  })
  const { user, dialog } = await open()
  await user.click(await dialog.findByRole("button", { name: "Conferir" }))
  expect(await dialog.findByText("o token da conta não move cartões")).toBeInTheDocument()
  expect(dialog.queryByRole("button", { name: "Acompanhar este quadro" })).toBeNull()
  api.checkFlow.mockResolvedValueOnce({ ...clean, warnings: ["Atenção"] })
  await user.click(dialog.getByRole("button", { name: "Conferir" }))
  expect(await dialog.findByRole("button", { name: "Acompanhar este quadro" })).toBeEnabled()
  expect(dialog.getByText("Atenção")).toBeInTheDocument()
})

it("com vários quadros, a pessoa escolhe, e a fila é obrigatória", async () => {
  api.listBoards.mockResolvedValue([sprint, support])
  const { user, dialog } = await open()
  const board = await dialog.findByRole("combobox", { name: "Quadro" })
  expect(dialog.queryByRole("combobox", { name: "Fila" })).toBeNull()
  await choose(user, board, "Suporte")
  expect(dialog.getByRole("button", { name: "Conferir" })).toBeDisabled()
  await choose(user, dialog.getByRole("combobox", { name: "Fila" }), "Fazendo")
  expect(dialog.getByRole("button", { name: "Conferir" })).toBeEnabled()
})

it("abre com o que está salvo, sem a coluna que sumiu, e deixa de acompanhar", async () => {
  const { user, dialog } = await open({ flow, flowError: "a coluna sumiu" })
  expect(screen.getByText("O cartão não anda: a coluna sumiu.")).toBeInTheDocument()
  expect(await dialog.findByRole("combobox", { name: "Em revisão" })).toHaveTextContent("Não mover")
  expect(dialog.getByRole("combobox", { name: "Concluída" })).toHaveTextContent("Não mover")
  await user.click(dialog.getByRole("button", { name: "Deixar de acompanhar" }))
  await waitFor(() => expect(api.clearFlow).toHaveBeenCalledWith("trg-1"))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
})

it("avisa quando o quadro salvo não aparece mais", async () => {
  api.listBoards.mockResolvedValue([support, { ...support, id: "7", name: "Outro" }])
  const { dialog } = await open({ flow })
  expect(await dialog.findByText(/O quadro Sprint, salvo antes, não aparece mais no GitLab/)).toBeInTheDocument()
})

it("sem quadros ou sem resposta do servidor, diz o que fazer e ainda deixa desligar", async () => {
  api.listBoards.mockResolvedValueOnce([])
  const first = await open({ provider: "github" })
  expect(await first.dialog.findByText(/Crie um em Projects/)).toBeInTheDocument()
  expect(first.dialog.queryByRole("button", { name: "Deixar de acompanhar" })).toBeNull()
  await first.user.keyboard("{Escape}")
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())

  api.listBoards.mockRejectedValueOnce(new Error("fora do ar"))
  await first.user.click(screen.getByRole("button", { name: /Acompanhar pelo quadro/ }))
  expect(await screen.findByText("Não foi possível carregar os quadros: fora do ar")).toBeInTheDocument()
  await first.user.click(screen.getByRole("button", { name: "Tentar de novo" }))
  expect(await screen.findByRole("combobox", { name: "Quadro" })).toBeInTheDocument()
})

it("explica no GitLab que os quadros de grupo não aparecem", async () => {
  api.listBoards.mockResolvedValue([])
  const { dialog } = await open()
  expect(await dialog.findByText(/quadros de grupo não aparecem/)).toBeInTheDocument()
})

it("só oferece os comandos de quem move cartões quando as regras deixam", async () => {
  const { dialog } = await open()
  await dialog.findByRole("combobox", { name: "Fila" })
  expect(dialog.queryByRole("switch")).toBeNull()
})

it("aceita os comandos de quem move cartões, com a organização e o time deixando", async () => {
  api.getPolicy.mockResolvedValue({ ...policy(), boardMovers: { value: true, origin: "organization" } })
  const { user, dialog } = await open({ teamId: "team-web" })
  await user.click(await dialog.findByRole("switch", { name: "Quem move cartões também comanda o agente" }))
  expect(api.getPolicy).toHaveBeenCalledWith("team-web")
  await user.click(dialog.getByRole("button", { name: "Conferir" }))
  await waitFor(() => expect(api.checkFlow).toHaveBeenCalledWith("trg-1", expect.objectContaining({ anyMover: true })))
})

it("mostra as recusas do servidor sem fechar", async () => {
  api.checkFlow.mockRejectedValueOnce(new Error("sem acesso"))
  api.setFlow.mockRejectedValue(new Error("mudou"))
  api.clearFlow.mockRejectedValue(new Error("banco fora"))
  const { user, dialog } = await open({ flow })
  await user.click(await dialog.findByRole("button", { name: "Conferir" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível conferir o quadro", { description: "sem acesso" })
  )
  await user.click(dialog.getByRole("button", { name: "Conferir" }))
  await user.click(await dialog.findByRole("button", { name: "Acompanhar este quadro" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível acompanhar o quadro", { description: "mudou" })
  )
  await user.click(dialog.getByRole("button", { name: "Deixar de acompanhar" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível deixar de acompanhar o quadro", {
      description: "banco fora",
    })
  )
  expect(screen.getByRole("dialog")).toBeInTheDocument()
})

it.each([
  ["acme-bot", "O agente age com @acme-bot, a conta do time, que nunca o comanda."],
  [undefined, "O agente age sempre com a sua conta."],
])("diz com que conta o agente age: %s", async (teamAccount, text) => {
  const { dialog } = await open({ teamAccount, flow: { ...flow, anyMover: true } })
  expect(await dialog.findByText(new RegExp(text))).toBeInTheDocument()
})

it("quem não é dono só vê o quadro, e nada quando não há um", () => {
  const view = renderWithQuery(<FlowEditor trigger={trigger({ can: ["trigger:view"], flow })} />)
  expect(screen.getByText("Acompanha o quadro Sprint")).toBeInTheDocument()
  expect(screen.queryByRole("button")).toBeNull()
  view.unmount()
  renderWithQuery(<FlowEditor trigger={trigger({ can: ["trigger:view"] })} />)
  expect(screen.queryByText(/quadro/)).toBeNull()
})
