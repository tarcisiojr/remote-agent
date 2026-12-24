import { useState } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type Split, type SplitPart } from "@/lib/api"
import { account, policy, renderWithQuery } from "@/test/render"
import { SplitsPage, type SplitPlace } from "./splits-page"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listSplits: vi.fn(),
    getSplit: vi.fn(),
    splitRoom: vi.fn(),
    createSplit: vi.fn(),
    confirmSplit: vi.fn(),
    continueSplit: vi.fn(),
    cancelSplit: vi.fn(),
    separateSplit: vi.fn(),
    deleteSplit: vi.fn(),
    movePart: vi.fn(),
    listBlueprints: vi.fn(),
    listAgents: vi.fn(),
    listConnections: vi.fn(),
    listRepositories: vi.fn(),
    getPolicy: vi.fn(),
    matchConnection: vi.fn(),
    getOrganization: vi.fn(),
    listTeams: vi.fn(),
    listSecrets: vi.fn(),
    listTeamVariables: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("sonner", () => ({ toast }))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

const now = new Date("2026-12-20T12:30:00Z")
const REPO = "https://git.example.com/acme/api.git"
const part = (key: string, p: Partial<SplitPart> = {}): SplitPart => ({
  key,
  title: { p1: "API", p2: "Tela" }[key] ?? "Juntar as partes",
  text: `faça ${key}`,
  state: "running",
  attempt: 1,
  branch: `agent/spl-1/${key}-1`,
  ...p,
})
const split = (p: Partial<Split> = {}): Split => ({
  id: "spl-1",
  state: "running",
  title: "Trocar o login",
  repoUrl: REPO,
  blueprint: "linux",
  permissionMode: "bypassPermissions",
  variables: { mode: "none" },
  parts: [part("p1"), part("p2", { state: "waiting", detail: "esperando uma vaga" })],
  createdAt: "2026-12-20T12:00:00Z",
  updatedAt: "2026-12-20T12:00:00Z",
  ...p,
})

const onOpenSession = vi.fn()
const onShowSandbox = vi.fn()

function Page({ start }: { start: SplitPlace }) {
  const [place, setPlace] = useState(start)
  return (
    <SplitsPage
      place={place}
      onPlace={setPlace}
      now={now}
      onOpenSession={onOpenSession}
      onShowSandbox={onShowSandbox}
    />
  )
}

/** Mostra uma tarefa como a API a devolve. */
function open(s: Split) {
  api.listSplits.mockResolvedValue([s])
  api.getSplit.mockResolvedValue(s)
  return renderWithQuery(<Page start={{ at: "split", id: s.id }} />)
}
const row = (name: string) => within(screen.getByRole("article", { name }))
const press = (name: string | RegExp) => userEvent.click(screen.getByRole("button", { name }))

beforeEach(() => {
  vi.resetAllMocks()
  api.listSplits.mockResolvedValue([])
  api.splitRoom.mockResolvedValue({ need: 3, have: 1, reserved: 0, limit: 20, missing: 0 })
  api.listBlueprints.mockResolvedValue([{ id: "linux", name: "Linux", source: "builtin" }])
  api.listAgents.mockResolvedValue([{ id: "claude", name: "Claude Code", enabled: true, default: true, prompt: "arg" }])
  api.listConnections.mockResolvedValue([account({ provider: "github", baseUrl: "https://git.example.com" })])
  api.listRepositories.mockResolvedValue([])
  api.getPolicy.mockResolvedValue(policy())
  api.matchConnection.mockResolvedValue({
    connectionId: "con-trabalho",
    reason: "",
    blocked: "",
    candidates: [account()],
  })
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: { maintainersEdit: false } })
  api.listTeams.mockResolvedValue([])
  api.listSecrets.mockResolvedValue([])
  for (const act of [api.continueSplit, api.cancelSplit, api.deleteSplit, api.movePart])
    act.mockResolvedValue(undefined)
})

it("a lista põe primeiro o que espera a pessoa e leva até a tarefa, com o foco", async () => {
  const asking = split({ id: "spl-2", title: "Proposta", state: "proposed" })
  api.listSplits.mockResolvedValue([split(), asking])
  api.getSplit.mockResolvedValue(split())
  renderWithQuery(<Page start={{ at: "list" }} />)
  const rows = await screen.findAllByRole("listitem")
  expect(rows[0].textContent).toContain("Proposta")
  expect(rows[0].textContent).toContain("Espera a sua confirmação")
  expect(screen.getByText(/1 espera você · 2 tarefas/)).toBeTruthy()
  await press(/Trocar o login/)
  expect(await screen.findByRole("heading", { name: "Trocar o login" })).toBeTruthy()
  expect(screen.getByRole("button", { name: "Tarefas divididas" })).toHaveFocus()
  await press("Tarefas divididas")
  expect(await screen.findByText(/1 espera você/)).toBeTruthy()
})

it("sem nenhuma, explica; quem não cria sandboxes não divide", async () => {
  const { unmount } = renderWithQuery(<Page start={{ at: "list" }} />)
  expect(await screen.findByText("Nenhuma tarefa dividida")).toBeTruthy()
  expect(screen.getByRole("button", { name: "Dividir uma tarefa" })).toBeTruthy()
  unmount()
  renderWithQuery(<Page start={{ at: "list" }} />, { can: [] })
  await screen.findByText("Nenhuma tarefa dividida")
  expect(screen.queryByRole("button", { name: "Dividir uma tarefa" })).toBeNull()
})

it("a falha ao carregar deixa tentar de novo", async () => {
  api.listSplits.mockRejectedValueOnce(new Error("sem rede"))
  renderWithQuery(<Page start={{ at: "list" }} />)
  expect(await screen.findByText(/sem rede/)).toBeTruthy()
  await press("Tentar de novo")
  expect(await screen.findByText("Nenhuma tarefa dividida")).toBeTruthy()
})

it("mostra cada parte, o gasto e quem precisa de resposta", async () => {
  open(
    split({
      cost: { cost: 1_500_000, currency: "USD" },
      parts: [
        part("p1", {
          sandboxId: "sbx-1",
          sandboxState: "running",
          session: "tarefa",
          alert: { kind: "question", text: "Posso apagar?", at: "2026-12-20T12:00:00Z" },
        }),
        part("p2", { state: "waiting", detail: "esperando uma vaga" }),
      ],
    })
  )
  expect(await screen.findByText("Uma parte espera você")).toBeTruthy()
  expect(screen.getByText(/1,50/)).toBeTruthy()
  expect(row("API").getByText("Posso apagar?")).toBeTruthy()
  expect(row("API").getByText("agent/spl-1/p1-1")).toBeTruthy()
  expect(row("Tela").getByText("esperando uma vaga")).toBeTruthy()
  expect(await screen.findByText(/Etapa final: junta os branches e abre um PR/)).toBeTruthy()
  await press("Responder: API")
  expect(onOpenSession).toHaveBeenCalledWith("sbx-1", "tarefa")
})

it("o que o agente escreveu é só texto", async () => {
  const summary = "**pronto** [veja](https://evil.example.com) <img src=x>"
  open(split({ parts: [part("p1", { state: "done", commit: "c0ffee123", summary }), part("p2")] }))
  await screen.findByRole("article", { name: "API" })
  await userEvent.click(row("API").getByRole("button", { name: "O que o agente disse que fez" }))
  expect(await screen.findByText(summary)).toBeTruthy()
  expect(row("API").queryByRole("link")).toBeNull()
})

it("refaz a que falhou, segue sem ela e conclui a que não avisou", async () => {
  open(split({ parts: [part("p1", { state: "failed", detail: "a sandbox sumiu" }), part("p2")] }))
  await screen.findByText("a sandbox sumiu")
  await press("Refazer: API")
  await waitFor(() => expect(api.movePart).toHaveBeenLastCalledWith("spl-1", "p1", "retry"))
  await waitFor(() => expect(screen.getByRole("button", { name: "Seguir sem: API" })).toBeEnabled())
  await press("Seguir sem: API")
  await userEvent.click(await screen.findByRole("button", { name: "Seguir sem ela" }))
  await waitFor(() => expect(api.movePart).toHaveBeenLastCalledWith("spl-1", "p1", "skip"))
  api.movePart.mockRejectedValue(new ApiError(409, "conflict", "envie o branch"))
  await press("Dar por concluída: Tela")
  await waitFor(() => expect(api.movePart).toHaveBeenLastCalledWith("spl-1", "p2", "finish"))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("refazer a que tem sandbox pede confirmação, e a suspensa leva até ela", async () => {
  open(split({ parts: [part("p1", { sandboxId: "sbx-1", sandboxState: "suspended" }), part("p2")] }))
  await screen.findByText("Sandbox suspensa")
  await press("Mostrar a sandbox: API")
  expect(onShowSandbox).toHaveBeenCalledWith("sbx-1")
  await press("Refazer: API")
  expect(await screen.findByText(/é apagada, com o que não foi enviado/)).toBeTruthy()
  expect(api.movePart).not.toHaveBeenCalled()
  await press("Apagar e refazer")
  await waitFor(() => expect(api.movePart).toHaveBeenCalledWith("spl-1", "p1", "retry"))
})

it("cancela tudo e separa os MRs só depois de confirmar", async () => {
  open(split())
  await screen.findByRole("heading", { name: "Trocar o login" })
  await press(/Ficar com um/)
  await press("Ficar com separados")
  await waitFor(() => expect(api.separateSplit).toHaveBeenCalledWith("spl-1"))
  await waitFor(() => expect(screen.getByRole("button", { name: "Cancelar a tarefa" })).toBeEnabled())
  await press("Cancelar a tarefa")
  expect(api.cancelSplit).not.toHaveBeenCalled()
  await press("Cancelar tudo")
  await waitFor(() => expect(api.cancelSplit).toHaveBeenCalledWith("spl-1"))
})

it("a que voltou de um backup só anda se a pessoa continuar", async () => {
  open(split({ held: true }))
  await screen.findByText("Parada desde o backup")
  expect(screen.queryByRole("button", { name: /Refazer/ })).toBeNull()
  await press("Continuar a tarefa")
  await waitFor(() => expect(api.continueSplit).toHaveBeenCalledWith("spl-1"))
})

it("a que terminou mostra o que revisar, e o registro sai", async () => {
  const join = part("join", { state: "done", commit: "c0ffee", changeUrl: "https://git.example.com/acme/api/pull/9" })
  open(
    split({
      state: "done",
      join,
      parts: [part("p1", { state: "done", commit: "a" }), part("p2", { state: "skipped" })],
    })
  )
  expect((await screen.findByRole("link", { name: /Com tudo/ })).getAttribute("href")).toBe(join.changeUrl)
  expect(screen.getByRole("article", { name: "Etapa final" })).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Cancelar a tarefa" })).toBeNull()
  await press("Apagar o registro")
  await press("Apagar registro")
  await waitFor(() => expect(api.deleteSplit).toHaveBeenCalledWith("spl-1"))
  expect(await screen.findByRole("button", { name: /Trocar o login/ })).toBeTruthy()
})

it("abre os MRs separados que faltaram", async () => {
  open(split({ state: "done", separate: true, parts: [part("p1", { state: "done", commit: "a" })] }))
  await userEvent.click(await screen.findByRole("button", { name: /que faltam/ }))
  await waitFor(() => expect(api.separateSplit).toHaveBeenCalledWith("spl-1"))
})

it("diz quando a tarefa não existe mais", async () => {
  api.getSplit.mockRejectedValue(new ApiError(404, "not_found", "não encontrado"))
  renderWithQuery(<Page start={{ at: "split", id: "spl-9" }} />)
  expect(await screen.findByText(/não existe mais/)).toBeTruthy()
})

it("a proposta de um agente só começa como a pessoa a deixou", async () => {
  open(split({ state: "proposed", byAgent: true }))
  await screen.findByRole("heading", { name: "Um agente propôs dividir esta tarefa" })
  const text = screen.getByLabelText("O que o agente da parte 1 faz")
  expect(text).toHaveValue("faça p1")
  await userEvent.clear(text)
  expect(screen.getByRole("button", { name: "Confirmar e começar" })).toBeDisabled()
  await userEvent.type(text, "só a rota")
  api.confirmSplit.mockResolvedValue(split())
  api.getSplit.mockResolvedValue(split())
  await press("Confirmar e começar")
  await waitFor(() =>
    expect(api.confirmSplit).toHaveBeenCalledWith(
      "spl-1",
      expect.objectContaining({
        title: "Trocar o login",
        parts: [
          { title: "API", text: "só a rota" },
          { title: "Tela", text: "faça p2" },
        ],
        variables: { mode: "none" },
        permissionMode: "bypassPermissions",
      })
    )
  )
  expect(await screen.findByText("Em andamento")).toBeTruthy()
})

it("recusar a proposta volta à lista", async () => {
  open(split({ state: "proposed", byAgent: true }))
  await userEvent.click(await screen.findByRole("button", { name: "Recusar a proposta" }))
  await press("Recusar proposta")
  await waitFor(() => expect(api.cancelSplit).toHaveBeenCalledWith("spl-1"))
  expect(await screen.findByRole("button", { name: /Trocar o login/ })).toBeTruthy()
})

it("cria uma divisão, dentro do máximo de partes", async () => {
  api.createSplit.mockResolvedValue(split())
  api.getSplit.mockResolvedValue(split())
  const user = userEvent.setup()
  renderWithQuery(<Page start={{ at: "new" }} />)
  const submit = await screen.findByRole("button", { name: "Começar as partes" })
  expect(submit).toBeDisabled()
  expect(screen.getByRole("button", { name: "Tirar a parte 1" })).toBeDisabled()
  await user.type(screen.getByLabelText("Do que se trata"), "Login")
  await user.type(screen.getByLabelText("Repositório"), REPO)
  await user.type(screen.getByLabelText("Parte 1"), "API")
  await user.type(screen.getByLabelText("O que o agente da parte 1 faz"), "faça a api")
  await user.type(screen.getByLabelText("Parte 2"), "Tela")
  await user.type(screen.getByLabelText("O que o agente da parte 2 faz"), "faça a tela")
  const more = screen.getByRole("button", { name: "Incluir parte" })
  await user.click(more)
  await user.click(more)
  expect(more).toBeDisabled()
  await user.click(screen.getByRole("button", { name: "Tirar a parte 4" }))
  await user.click(screen.getByRole("button", { name: "Tirar a parte 3" }))
  expect(screen.getByLabelText("Parte 2")).toHaveFocus()
  await waitFor(() => expect(submit).toBeEnabled())
  await user.click(submit)
  await waitFor(() =>
    expect(api.createSplit).toHaveBeenCalledWith(
      expect.objectContaining({ title: "Login", repoUrl: REPO, blueprint: "auto", variables: { mode: "none" } })
    )
  )
  expect(await screen.findByRole("heading", { name: "Trocar o login" })).toBeTruthy()
})

it("diz por que não começou, e a regra que não deixa dividir", async () => {
  const p = policy()
  api.getPolicy.mockResolvedValue({ ...p, split: { ...p.split, enabled: { value: false, origin: "organization" } } })
  open(split({ state: "proposed" }))
  expect(await screen.findByText(/A organização não deixa dividir tarefas/)).toBeTruthy()
  expect(screen.getByRole("button", { name: "Confirmar e começar" })).toBeDisabled()
})

it("a recusa da API aparece no formulário", async () => {
  api.confirmSplit.mockRejectedValue(new ApiError(422, "validation_failed", "o repositório saiu da lista."))
  open(split({ state: "proposed" }))
  await userEvent.click(await screen.findByRole("button", { name: "Confirmar e começar" }))
  expect(await screen.findByText(/o repositório saiu da lista/)).toBeTruthy()
})

it("avisa antes de confirmar que falta sandbox, e refaz a conta quando a divisão muda", async () => {
  api.splitRoom.mockImplementation(async (parts: number, separate: boolean) =>
    separate
      ? { need: parts, have: 18, reserved: 0, limit: 20, missing: 0 }
      : { need: parts + 1, have: 18, reserved: 1, limit: 20, missing: 2 }
  )
  open(split({ state: "proposed", base: "main" }))
  expect(
    await screen.findByText(/Falta lugar para 2 sandboxes: esta tarefa precisa de 3, e você tem 18 de 20/)
  ).toBeTruthy()
  await userEvent.click(screen.getByRole("checkbox", { name: /por parte/ }))
  await waitFor(() => expect(screen.queryByText(/Falta lugar/)).toBeNull())
  expect(api.splitRoom).toHaveBeenLastCalledWith(2, true)

  // O branch apagado segue vazio: vale o padrão do repositório.
  await userEvent.clear(screen.getByLabelText("Branch de onde partem"))
  api.confirmSplit.mockResolvedValue(split())
  await press("Confirmar e começar")
  await waitFor(() => expect(api.confirmSplit).toHaveBeenCalled())
  expect(api.confirmSplit.mock.calls[0][1].base).toBeUndefined()
})

it("refazer diz que o MR aberto continua aberto, e o da tentativa anterior aparece", async () => {
  const changeUrl = "https://git.example.com/acme/api/pull/9"
  const past = "https://git.example.com/acme/api/pull/4"
  open(split({ separate: true, parts: [part("p1", { state: "failed", changeUrl, pastChanges: [past] }), part("p2")] }))
  await screen.findByRole("article", { name: "API" })
  expect(row("API").getByRole("link", { name: /tentativa anterior/ })).toHaveAttribute("href", past)
  await press("Refazer: API")
  expect(await screen.findByText(/continua aberto/)).toBeTruthy()
  expect(api.movePart).not.toHaveBeenCalled()
  await press("Refazer")
  await waitFor(() => expect(api.movePart).toHaveBeenCalledWith("spl-1", "p1", "retry"))
})

it("a que falhou com a sandbox ligada pode ser concluída", async () => {
  open(split({ parts: [part("p1", { state: "failed", sandboxId: "sbx-1", sandboxState: "running" }), part("p2")] }))
  await userEvent.click(await screen.findByRole("button", { name: "Dar por concluída: API" }))
  await waitFor(() => expect(api.movePart).toHaveBeenCalledWith("spl-1", "p1", "finish"))
})

it("diz que branches ficaram sem MR, sem oferecer o que não consegue fazer", async () => {
  const left = "agent/spl-1/p1-1"
  open(split({ state: "done", separate: true, leftOut: [left], parts: [part("p1", { state: "done", commit: "a" })] }))
  expect(await screen.findByRole("heading", { name: /Um branch ficou sem/ })).toBeTruthy()
  expect(screen.getAllByText(new RegExp(left)).length).toBeGreaterThan(1)
  expect(screen.queryByRole("button", { name: /que faltam/ })).toBeNull()
})
