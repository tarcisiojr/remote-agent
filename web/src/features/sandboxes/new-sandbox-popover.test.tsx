import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { account, PERSONAL_ACCOUNT, policy, TEAM_WEB, renderWithQuery } from "@/test/render"
import type { Me } from "@/lib/api"
import { NewSandboxPopover } from "./new-sandbox-popover"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listBlueprints: vi.fn(),
    createSandbox: vi.fn(),
    suspendSandbox: vi.fn(),
    getPolicy: vi.fn(),
    matchConnection: vi.fn(),
    listConnections: vi.fn(),
    listTeamAccounts: vi.fn(),
    searchRepositories: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

beforeEach(() => {
  vi.clearAllMocks()
  api.listBlueprints.mockResolvedValue([])
  api.getPolicy.mockResolvedValue(policy({ sizes: [] }))
  api.listConnections.mockResolvedValue([])
  api.matchConnection.mockResolvedValue({ connectionId: "", reason: "not_connected", candidates: [] })
})

async function open(me: Partial<Me> = {}) {
  const user = userEvent.setup()
  const onCreated = vi.fn()
  renderWithQuery(<NewSandboxPopover onCreated={onCreated} />, me)
  await user.click(screen.getByRole("button", { name: "Nova sandbox" }))
  await screen.findByLabelText("Repositório")
  return { user, onCreated }
}

it("cria a sandbox só com o que foi preenchido", async () => {
  api.createSandbox.mockResolvedValue({ id: "sbx-1" })
  const { user, onCreated } = await open()
  await user.type(screen.getByLabelText("Do que se trata"), " Corrigir o login ")
  await user.type(screen.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  await waitFor(() => expect(onCreated).toHaveBeenCalledWith("sbx-1"))
  expect(api.createSandbox).toHaveBeenCalledWith({
    title: "Corrigir o login",
    blueprint: "auto",
    repoUrl: "https://gitlab.com/g/p",
    branch: undefined,
    saveWip: undefined,
  })
})

it("não envia um repositório inválido", async () => {
  const { user } = await open()
  await user.type(screen.getByLabelText("Repositório"), "http://gitlab.com/g/p")
  await user.tab()
  expect(await screen.findByText(/Use a URL HTTPS/)).toBeInTheDocument()
  expect(screen.getByRole("button", { name: "Criar sandbox" })).toBeDisabled()
})

it("mostra por que não criou e mantém o formulário", async () => {
  api.createSandbox.mockRejectedValue(new Error("limite de 5 sandboxes"))
  const { user, onCreated } = await open()
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível criar a sandbox", {
      description: "limite de 5 sandboxes",
    })
  )
  expect(onCreated).not.toHaveBeenCalled()
  expect(screen.getByLabelText("Repositório")).toBeInTheDocument()
})

it("põe a sandbox num time de quem tem um", async () => {
  api.createSandbox.mockResolvedValue({ id: "sbx-1" })
  const { user } = await open({ teams: [TEAM_WEB] })
  await user.click(screen.getByRole("combobox", { name: "Quem vê" }))
  await user.click(await screen.findByRole("option", { name: "Time Web" }))
  expect(await screen.findByText(/O terminal continua só seu/)).toBeInTheDocument()
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  await waitFor(() => expect(api.createSandbox).toHaveBeenCalledWith(expect.objectContaining({ teamId: "team-web" })))
})

it("não fala de times a quem não está em nenhum", async () => {
  await open()
  expect(screen.queryByLabelText("Quem vê")).toBeNull()
})

it("avisa que sem conta só clona repositório público, e deixa criar", async () => {
  const { user } = await open()
  await user.type(screen.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  expect(await screen.findByText(/só dá para clonar repositório público/)).toBeInTheDocument()
  expect(screen.queryByLabelText("Conta de código")).toBeNull()
  expect(screen.getByRole("button", { name: "Criar sandbox" })).toBeEnabled()
})

it("mostra a conta do repositório quando há mais de uma e deixa trocar", async () => {
  api.matchConnection.mockResolvedValue({
    connectionId: "con-trabalho",
    reason: "",
    candidates: [account(), PERSONAL_ACCOUNT],
  })
  api.createSandbox.mockResolvedValue({ id: "sbx-1" })
  const { user, onCreated } = await open()
  await user.type(screen.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  const field = await screen.findByLabelText("Conta de código")
  expect(field).toHaveTextContent("Trabalho")
  await user.click(field)
  await user.click(await screen.findByRole("option", { name: "Pessoal" }))
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  await waitFor(() => expect(onCreated).toHaveBeenCalled())
  expect(api.createSandbox).toHaveBeenCalledWith(expect.objectContaining({ connectionId: "con-pessoal" }))
})

it("não envia a conta escolhida para o servidor anterior", async () => {
  api.matchConnection.mockImplementation(async (url: string) =>
    url.startsWith("https://gitlab.com")
      ? { connectionId: "con-trabalho", reason: "", candidates: [account(), PERSONAL_ACCOUNT] }
      : { connectionId: "", reason: "not_connected", candidates: [] }
  )
  api.createSandbox.mockResolvedValue({ id: "sbx-1" })
  const { user, onCreated } = await open()
  const repo = screen.getByLabelText("Repositório")
  await user.type(repo, "https://gitlab.com/g/p")
  await user.click(await screen.findByLabelText("Conta de código"))
  await user.click(await screen.findByRole("option", { name: "Pessoal" }))
  await user.clear(repo)
  await user.type(repo, "https://github.com/g/p{Enter}")
  await waitFor(() => expect(onCreated).toHaveBeenCalled())
  expect(api.createSandbox).toHaveBeenCalledWith(expect.objectContaining({ connectionId: undefined }))
})

it("escolhe entre os tamanhos do time, e esquece o que ele não permite", async () => {
  api.createSandbox.mockResolvedValue({ id: "sbx-1" })
  api.getPolicy.mockImplementation((teamId: string) =>
    Promise.resolve(teamId ? policy({ sizes: [{ name: "Pequeno", cpus: 1, memoryMb: 2048 }] }) : policy())
  )
  const { user, onCreated } = await open({ teams: [TEAM_WEB] })
  await user.click(await screen.findByRole("combobox", { name: "Tamanho" }))
  await user.click(await screen.findByRole("option", { name: "Médio · 2 CPUs · 4 GB" }))
  await user.click(screen.getByRole("combobox", { name: "Quem vê" }))
  await user.click(await screen.findByRole("option", { name: "Time Web" }))
  await waitFor(() => expect(screen.getByRole("combobox", { name: "Tamanho" })).toHaveTextContent("O do blueprint"))
  await user.click(screen.getByRole("combobox", { name: "Tamanho" }))
  await user.click(await screen.findByRole("option", { name: "Pequeno · 1 CPU · 2 GB" }))
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  await waitFor(() => expect(onCreated).toHaveBeenCalled())
  expect(api.createSandbox).toHaveBeenCalledWith(expect.objectContaining({ size: "Pequeno", teamId: "team-web" }))
})

it("no limite de ligadas, suspende uma e cria sem perder o formulário", async () => {
  api.createSandbox
    .mockRejectedValueOnce(
      Object.assign(new Error("limite"), { code: "running_limit", sandboxes: [{ id: "sbx-9", title: "Fila" }] })
    )
    .mockResolvedValueOnce({ id: "sbx-1" })
  api.suspendSandbox.mockResolvedValue({ id: "sbx-9" })
  const { user, onCreated } = await open()
  await user.type(screen.getByLabelText("Do que se trata"), "Corrigir o login")
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  await user.click(await screen.findByRole("button", { name: "Suspender Fila e continuar" }))
  await waitFor(() => expect(onCreated).toHaveBeenCalledWith("sbx-1"))
  expect(api.suspendSandbox).toHaveBeenCalledWith("sbx-9")
  expect(api.createSandbox).toHaveBeenLastCalledWith(expect.objectContaining({ title: "Corrigir o login" }))
  expect(toast.error).not.toHaveBeenCalled()
})

it("com o time no limite, diz o que fazer mesmo sem nenhuma sua para suspender", async () => {
  api.createSandbox.mockRejectedValueOnce(Object.assign(new Error("cheio"), { code: "team_running_limit" }))
  const { user } = await open()
  await user.click(screen.getByRole("button", { name: "Criar sandbox" }))
  const alert = await screen.findByRole("alert")
  expect(alert).toHaveTextContent("O time está no limite de sandboxes ligadas")
  expect(alert).toHaveTextContent("Espere alguém liberar uma vaga ou peça à administração")
  expect(within(alert).queryByRole("list")).toBeNull()
  expect(toast.error).not.toHaveBeenCalled()
})

it("avisa que o time atingiu o orçamento assim que ele é escolhido", async () => {
  api.getPolicy.mockImplementation(async (id?: string) => ({
    ...policy(),
    ...(id === "team-web" && { budget: { month: "2026-12", returnsOn: "2027-01-01" } }),
  }))
  const { user } = await open({ teams: [TEAM_WEB] })
  expect(screen.queryByText(/atingiu o orçamento/)).toBeNull()
  await user.click(screen.getByRole("combobox", { name: "Quem vê" }))
  await user.click(await screen.findByRole("option", { name: "Time Web" }))
  expect(await screen.findByText(/atingiu o orçamento de dezembro/)).toHaveTextContent(
    "Novas sandboxes voltam em 1º de janeiro, ou quando a administração aumentar o valor. Para criar agora, escolha “Só eu”."
  )
})

const found = (name: string, allowed = true) => ({ name, url: `https://${name}`, allowed })

it("sugere os repositórios das contas e preenche a URL do escolhido", async () => {
  let down = true
  api.listConnections.mockResolvedValue([account(), { ...PERSONAL_ACCOUNT, baseUrl: "https://git.example.com" }])
  api.searchRepositories.mockImplementation(async (id: string, { page }: { page: number }) => {
    if (id === "con-pessoal") {
      if (down) throw new Error("o token não lista projetos")
      return { items: [found("git.example.com/ana/site")], nextPage: null }
    }
    return page === 1
      ? { items: [found("gitlab.com/acme/api"), found("gitlab.com/acme/<b>x</b>", false)], nextPage: 2 }
      : { items: [found("gitlab.com/acme/web")], nextPage: null }
  })
  const { user } = await open()
  const repo = screen.getByLabelText("Repositório")
  await user.type(repo, "acme")
  expect(await screen.findByRole("option", { name: "gitlab.com/acme/api" })).toBeInTheDocument()
  expect(api.searchRepositories).toHaveBeenCalledWith("con-trabalho", { term: "acme", page: 1, teamId: "" }, undefined)
  // O nome vem do servidor: aparece como texto, e o que a lista não libera não dá para escolher.
  expect(screen.getByRole("option", { name: /<b>x<\/b>Não liberado/ })).toHaveAttribute("aria-disabled", "true")
  expect(screen.getByText(/Não deu para procurar em Pessoal: o token não lista projetos/)).toBeInTheDocument()

  await user.click(screen.getByRole("option", { name: "Mostrar mais" }))
  const web = await screen.findByRole("option", { name: "gitlab.com/acme/web" })
  // Só falta a conta que falhou: ela é procurada de novo, e as outras não.
  expect(screen.queryByRole("option", { name: "Mostrar mais" })).toBeNull()
  down = false
  await user.click(screen.getByRole("option", { name: "Tentar de novo" }))
  expect(await screen.findByRole("option", { name: "git.example.com/ana/site" })).toBeInTheDocument()
  expect(screen.queryByText(/Não deu para procurar/)).toBeNull()
  expect(screen.queryByRole("option", { name: "Tentar de novo" })).toBeNull()
  expect(
    api.searchRepositories.mock.calls.filter(([id, { term }]) => id === "con-trabalho" && term === "acme")
  ).toHaveLength(2)
  expect(repo).toHaveValue("acme")
  await user.click(web)
  expect(repo).toHaveValue("https://gitlab.com/acme/web")
  await waitFor(() => expect(screen.queryByRole("option")).toBeNull())
})

it("quem digita o endereço não vê sugestões", async () => {
  api.listConnections.mockResolvedValue([account()])
  api.searchRepositories.mockResolvedValue({ items: [], nextPage: null })
  const { user } = await open()
  const repo = screen.getByLabelText("Repositório")
  await user.type(repo, "nada")
  expect(await screen.findByText(/Nenhum repositório encontrado/)).toBeInTheDocument()
  await user.clear(repo)
  await user.type(repo, "https://gitlab.com/g/p")
  await waitFor(() => expect(screen.queryByText(/Nenhum repositório encontrado/)).toBeNull())
  expect(screen.getByRole("button", { name: "Criar sandbox" })).toBeEnabled()
})

it("não cria num repositório que uma lista não libera, e diz quem muda", async () => {
  const blocked = "a organização não deixa os agentes trabalharem em gitlab.com/g/p; quem administra pode liberá-lo"
  api.matchConnection.mockResolvedValue({ connectionId: "", reason: "", blocked, candidates: [account()] })
  const { user } = await open()
  await user.type(screen.getByLabelText("Repositório"), "https://gitlab.com/g/p")
  expect(await screen.findByText(`${blocked}.`)).toBeInTheDocument()
  expect(screen.getByRole("button", { name: "Criar sandbox" })).toBeDisabled()
})

it("diz com que nome o agente trabalha quando a conta é a do time", async () => {
  const robot = {
    ...account({ id: "con-robo", name: "Robô da Web", username: "acme-bot" }),
    teamId: TEAM_WEB.id,
    repositories: { all: false, only: ["gitlab.com/acme/site"] },
  }
  api.listTeamAccounts.mockResolvedValue({ rules: { enabled: true, anyRepo: false }, items: [robot] })
  api.matchConnection.mockResolvedValue({ connectionId: "con-robo", reason: "", blocked: "", candidates: [robot] })
  const { user } = await open({ teams: [TEAM_WEB] })
  await user.type(screen.getByLabelText("Repositório"), "https://gitlab.com/acme/site")
  expect(await screen.findByText(/O agente trabalha como @acme-bot/)).toBeInTheDocument()
  await user.click(screen.getByRole("combobox", { name: "Conta de código" }))
  expect(await screen.findByText("Do time")).toBeInTheDocument()
  expect(api.matchConnection.mock.lastCall?.[1]).not.toHaveProperty("unattended")
})

it("a quem não tem conta, diz que o time tem uma para o repositório", async () => {
  const robot = { ...account(), teamId: TEAM_WEB.id, repositories: { all: false, only: ["gitlab.com/acme"] } }
  api.listTeamAccounts.mockResolvedValue({ rules: { enabled: true, anyRepo: false }, items: [robot] })
  const { user } = await open({ teams: [TEAM_WEB] })
  const repo = screen.getByLabelText("Repositório")
  await user.type(repo, "https://gitlab.com/acme/site")
  expect(await screen.findByText(/Para usar a do time Web, escolha-o em “Quem vê”/)).toBeInTheDocument()
  await user.clear(repo)
  await user.type(repo, "https://gitlab.com/outro/site")
  expect(await screen.findByText(/só dá para clonar repositório público/)).toBeInTheDocument()
})

it("na busca com a conta do time, diz que dá para colar o endereço", async () => {
  const robot = { ...account(), teamId: TEAM_WEB.id, repositories: { all: false, only: ["gitlab.com/acme"] } }
  api.listConnections.mockResolvedValue([])
  api.listTeamAccounts.mockResolvedValue({ rules: { enabled: true, anyRepo: false }, items: [robot] })
  api.searchRepositories.mockResolvedValue({
    items: [{ name: "gitlab.com/acme/site", url: "https://gitlab.com/acme/site", allowed: true }],
    nextPage: null,
  })
  const { user } = await open({ teams: [TEAM_WEB] })
  await user.click(screen.getByRole("combobox", { name: "Quem vê" }))
  await user.click(await screen.findByRole("option", { name: "Time Web" }))
  await user.type(screen.getByLabelText("Repositório"), "site")
  expect(await screen.findByText(/Não está na lista\? Cole o endereço/)).toBeInTheDocument()
})
