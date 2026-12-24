import { cleanup, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { account, OWNER_CAN, PERSONAL_ACCOUNT, policy, TEAM_WEB, renderWithQuery } from "@/test/render"
import type { Me } from "@/lib/api"
import type { SandboxView } from "../sessions/model"
import { SandboxMenu } from "./sandbox-menu"

const { api, toast } = vi.hoisted(() => ({
  api: {
    suspendSandbox: vi.fn(),
    resumeSandbox: vi.fn(),
    deleteSandbox: vi.fn(),
    renameSandbox: vi.fn(),
    keepSandbox: vi.fn(),
    getPolicy: vi.fn(),
    saveBlueprint: vi.fn(),
    openPreview: vi.fn(),
    listBlueprints: vi.fn(),
    getOrganization: vi.fn(),
    listTeams: vi.fn(),
    listConnections: vi.fn(),
    listTeamAccounts: vi.fn(),
    matchConnection: vi.fn(),
    setSandboxConnection: vi.fn(),
    getSandboxCost: vi.fn(),
    getHandoff: vi.fn(),
    getSandboxEditors: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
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
  can: OWNER_CAN.sandbox,
  ...p,
})

function open(s: SandboxView, me: Partial<Me> = {}) {
  renderWithQuery(<SandboxMenu sandbox={s} trigger={<button>Ações</button>} />, me)
  return userEvent.click(screen.getByRole("button", { name: "Ações" }))
}

beforeEach(() => {
  vi.clearAllMocks()
  for (const fn of Object.values(api)) fn.mockResolvedValue(undefined)
  api.saveBlueprint.mockResolvedValue({ id: "bp-1", name: "API pronta" })
  for (const list of [api.listBlueprints, api.listTeams, api.listConnections]) list.mockResolvedValue([])
  api.getPolicy.mockResolvedValue(policy())
  api.getSandboxCost.mockResolvedValue({})
  api.getHandoff.mockResolvedValue({ policy: { handoff: { value: true } } })
  api.getOrganization.mockResolvedValue({ name: "Acme", policy: { maintainersEdit: false } })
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
  expect(api.saveBlueprint).toHaveBeenLastCalledWith("sbx-abc", { name: "API pronta", description: "Com dependências" })
})

it("abre no navegador as portas da sandbox de quem é dono", async () => {
  const tab = { opener: {} as unknown, location: { href: "" }, close: vi.fn() }
  const windowOpen = vi.spyOn(window, "open").mockReturnValue(tab as unknown as Window)
  api.openPreview.mockResolvedValue({ url: "http://sbx-abc-8090.preview.localhost/" })
  await open(sandbox({ ports: [5173, 8090] }))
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
  await open(sandbox())
  expect(await screen.findByRole("menuitem", { name: "Nenhuma porta aberta" })).toBeTruthy()
})

it("não mostra as portas de quem não é dono", async () => {
  await open(sandbox({ ports: [8090], can: ["sandbox:view", "sandbox:rename"] }))
  await screen.findByRole("menuitem", { name: "Renomear" })
  expect(screen.queryByText("Abrir no navegador")).toBeNull()
})

it("não mostra as portas de uma sandbox suspensa", async () => {
  await open(sandbox({ state: "suspended", ports: [8090] }))
  await screen.findByRole("menuitem", { name: "Renomear" })
  expect(screen.queryByText("Abrir no navegador")).toBeNull()
})

it("mostra só o que a pessoa pode fazer na sandbox de um colega", async () => {
  await open(
    sandbox({
      ownerId: "bia",
      ownerName: "Bia",
      teamId: "team-web",
      ports: [8090],
      can: ["sandbox:activity", "sandbox:view"],
    }),
    { teams: [TEAM_WEB] }
  )
  expect(await screen.findByText("de Bia · time Web")).toBeTruthy()
  expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Só o dono altera esta sandbox"])
})

it("deixa o administrador suspender e apagar sem entrar", async () => {
  const can = ["sandbox:delete", "sandbox:suspend", "sandbox:view"]
  await open(sandbox({ ownerId: "bia", ownerName: "Bia", teamId: "team-outro", can }))
  expect(await screen.findByText("de Bia")).toBeTruthy()
  expect(screen.getAllByRole("menuitem").map((i) => i.textContent)).toEqual(["Suspender", "Apagar sandbox"])
})

it("salva o blueprint para um time", async () => {
  await open(sandbox(), { teams: [TEAM_WEB] })
  await userEvent.click(await screen.findByRole("menuitem", { name: "Salvar como blueprint" }))
  await userEvent.type(await screen.findByLabelText("Nome"), "API")
  await userEvent.click(screen.getByRole("combobox", { name: "Quem vê" }))
  await userEvent.click(await screen.findByRole("option", { name: "Time Web" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar blueprint" }))
  await waitFor(() =>
    expect(api.saveBlueprint).toHaveBeenCalledWith("sbx-abc", { name: "API", description: "", teamId: "team-web" })
  )
})

it("a cópia do que veio de outro time fica só com a pessoa", async () => {
  api.saveBlueprint.mockResolvedValue({ id: "bp-1", name: "API", private: true })
  await open(sandbox({ originTeam: "team-outro" }), { teams: [TEAM_WEB] })
  await userEvent.click(await screen.findByRole("menuitem", { name: "Salvar como blueprint" }))
  expect(await screen.findByText(/A cópia fica só com você/)).toBeTruthy()
  expect(screen.queryByText(/toda a organização/)).toBeNull()
  expect(screen.queryByRole("combobox", { name: "Quem vê" })).toBeNull()
  await userEvent.type(screen.getByLabelText("Nome"), "API")
  await userEvent.click(screen.getByRole("button", { name: "Salvar blueprint" }))
  await waitFor(() =>
    expect(api.saveBlueprint).toHaveBeenCalledWith("sbx-abc", { name: "API", description: "", teamId: undefined })
  )
})

it("a cópia de um blueprint do time fica no time", async () => {
  api.saveBlueprint.mockResolvedValue({ id: "bp-1", name: "API", teamId: "team-web" })
  await open(sandbox({ originTeam: "team-web" }), { teams: [TEAM_WEB] })
  await userEvent.click(await screen.findByRole("menuitem", { name: "Salvar como blueprint" }))
  expect(await screen.findByText(/blueprint do time Web, e a cópia fica nele/)).toBeTruthy()
  expect(screen.queryByRole("combobox", { name: "Quem vê" })).toBeNull()
  await userEvent.type(screen.getByLabelText("Nome"), "API")
  await userEvent.click(screen.getByRole("button", { name: "Salvar blueprint" }))
  await waitFor(() =>
    expect(api.saveBlueprint).toHaveBeenCalledWith("sbx-abc", { name: "API", description: "", teamId: "team-web" })
  )
})

it("o que foi lido com a conta de um time só vira blueprint dele, e de quem ainda é dele", async () => {
  await open(sandbox({ originTeam: "team-web", accountTeam: "team-web" }), { teams: [TEAM_WEB] })
  await userEvent.click(await screen.findByRole("menuitem", { name: "Salvar como blueprint" }))
  expect(await screen.findByText(/conta de código do time Web: a cópia fica nele/)).toBeTruthy()
  expect(screen.queryByRole("combobox", { name: "Quem vê" })).toBeNull()
  cleanup()

  await open(sandbox({ originTeam: "team-web", accountTeam: "team-web" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Salvar como blueprint" }))
  expect(await screen.findByText(/Ele não pode virar blueprint/)).toBeTruthy()
  await userEvent.type(screen.getByLabelText("Nome"), "API{Enter}")
  expect(screen.getByRole("button", { name: "Salvar blueprint" })).toBeDisabled()
  expect(api.saveBlueprint).not.toHaveBeenCalled()
})

const onGitLab = { repoUrl: "https://gitlab.com/g/p", connectionId: "con-trabalho" }

it("só oferece trocar a conta ao dono que tem mais de uma no servidor", async () => {
  api.listConnections.mockResolvedValue([account(), PERSONAL_ACCOUNT])
  await open(sandbox({ ...onGitLab, can: OWNER_CAN.sandbox.filter((a) => a !== "sandbox:account") }))
  await screen.findByRole("menuitem", { name: "Suspender" })
  expect(screen.queryByRole("menuitem", { name: "Trocar conta de código" })).toBeNull()
})

it("com uma conta só, não mostra a troca", async () => {
  api.listConnections.mockResolvedValue([account()])
  await open(sandbox(onGitLab))
  await screen.findByRole("menuitem", { name: "Suspender" })
  expect(screen.queryByRole("menuitem", { name: "Trocar conta de código" })).toBeNull()
})

it("troca a conta de código da sandbox", async () => {
  api.listConnections.mockResolvedValue([account(), PERSONAL_ACCOUNT])
  api.matchConnection.mockResolvedValue({
    connectionId: "con-trabalho",
    reason: "",
    candidates: [account(), PERSONAL_ACCOUNT],
  })
  api.setSandboxConnection.mockRejectedValueOnce(new Error("falhou"))
  await open(sandbox(onGitLab))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Trocar conta de código" }))
  const field = await screen.findByRole("combobox", { name: "Conta de código" })
  expect(field).toHaveTextContent("Trabalho")
  await userEvent.click(field)
  await userEvent.click(await screen.findByRole("option", { name: "Pessoal" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
  expect(api.setSandboxConnection).toHaveBeenLastCalledWith("sbx-abc", "con-pessoal")
})

it("não troca para a conta que a lista não libera, e diz antes", async () => {
  const blocked = "a conta de código não está liberada para gitlab.com/g/p; quem é dono dela pode liberá-lo"
  api.listConnections.mockResolvedValue([account(), PERSONAL_ACCOUNT])
  api.matchConnection.mockImplementation(async (_url: string, { connectionId }: { connectionId: string }) => ({
    connectionId: "con-trabalho",
    reason: "",
    blocked: connectionId === "con-pessoal" ? blocked : "",
    candidates: [account(), PERSONAL_ACCOUNT],
  }))
  await open(sandbox({ ...onGitLab, teamId: "team-web" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Trocar conta de código" }))
  await userEvent.click(await screen.findByRole("combobox", { name: "Conta de código" }))
  await userEvent.click(await screen.findByRole("option", { name: "Pessoal" }))
  expect(await screen.findByText(`${blocked}.`)).toBeInTheDocument()
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
  expect(api.matchConnection).toHaveBeenLastCalledWith(expect.anything(), {
    teamId: "team-web",
    connectionId: "con-pessoal",
  })
})

it("diz o que fazer quando a conta foi apagada e não há outra", async () => {
  api.matchConnection.mockResolvedValue({ connectionId: "", reason: "not_connected", candidates: [] })
  await open(sandbox(onGitLab))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Trocar conta de código" }))
  expect(await screen.findByText(/nenhuma outra é deste servidor/)).toBeTruthy()
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
})

it("mantém ligada por um tempo, dentro do máximo da política", async () => {
  await open(sandbox({ lifecycle: { suspendAt: new Date(Date.now() + 3_700_000).toISOString() } }))
  expect(await screen.findByText("Será suspensa em 1 hora se continuar sem uso.")).toBeTruthy()
  await userEvent.click(await screen.findByRole("menuitem", { name: "Manter ligada" }))
  expect(await screen.findByRole("menuitem", { name: "8 horas" })).toBeTruthy()
  expect(screen.queryByRole("menuitem", { name: "1 dia" })).toBeNull()
  await userEvent.click(screen.getByRole("menuitem", { name: "4 horas" }))
  await waitFor(() => expect(api.keepSandbox).toHaveBeenCalledWith("sbx-abc", { keepOnSeconds: 4 * 3600 }))
})

it("desfaz o pedido de manter ligada", async () => {
  await open(sandbox({ lifecycle: { awake: "kept", suspendAt: new Date().toISOString() } }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Manter ligada" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Voltar a suspender sem uso" }))
  await waitFor(() => expect(api.keepSandbox).toHaveBeenCalledWith("sbx-abc", { keepOnSeconds: 0 }))
})

it("fixa, solta e diz por que não pôde", async () => {
  api.keepSandbox.mockRejectedValue(new Error("limite de 3 fixadas"))
  await open(sandbox({ state: "suspended" }))
  expect(screen.queryByRole("menuitem", { name: "Manter ligada" })).toBeNull()
  await userEvent.click(await screen.findByRole("menuitem", { name: "Fixar para não ser apagada" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível mudar a sandbox", { description: "limite de 3 fixadas" })
  )
  expect(api.keepSandbox).toHaveBeenCalledWith("sbx-abc", { pinned: true })
})

it("solta uma fixada mesmo depois de a organização proibir fixar", async () => {
  api.getPolicy.mockResolvedValue(policy({ pinnedPerUser: 0 }))
  await open(sandbox({ state: "suspended", pinned: true }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Soltar" }))
  await waitFor(() => expect(api.keepSandbox).toHaveBeenCalledWith("sbx-abc", { pinned: false }))
})

it("troca o tamanho e avisa quando ele vale", async () => {
  await open(sandbox({ size: "Médio", teamId: "team-web" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Tamanho" }))
  const chosen = await screen.findByRole("menuitemradio", { name: "Médio · 2 CPUs · 4 GB" })
  expect(chosen).toBeChecked()
  await userEvent.click(screen.getByRole("menuitemradio", { name: "O do blueprint" }))
  await waitFor(() => expect(api.keepSandbox).toHaveBeenCalledWith("sbx-abc", { size: "" }))
  expect(api.getPolicy).toHaveBeenCalledWith("team-web")
  await waitFor(() => expect(toast.success).toHaveBeenCalled())
})

it("não oferece o que a política ou o papel não permitem", async () => {
  api.getPolicy.mockResolvedValue(policy({ keepOnMax: 0, pinnedPerUser: 0, sizes: [] }))
  await open(sandbox())
  await waitFor(() => expect(api.getPolicy).toHaveBeenCalled())
  expect(screen.queryByRole("menuitem", { name: /Manter ligada|Fixar|Tamanho/ })).toBeNull()
})

it("nem consulta a política de quem só suspende e apaga", async () => {
  await open(sandbox({ can: ["sandbox:view", "sandbox:suspend", "sandbox:delete"] }))
  await screen.findByRole("menuitem", { name: "Suspender" })
  expect(api.getPolicy).not.toHaveBeenCalled()
})

it("no limite de ligadas, suspende outra e retoma", async () => {
  api.resumeSandbox.mockRejectedValueOnce(
    Object.assign(new Error("limite"), {
      code: "running_limit",
      sandboxes: [{ id: "sbx-1", title: "Fila" }, { id: "sbx-2" }],
    })
  )
  await open(sandbox({ state: "suspended" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Retomar" }))
  const dialog = await screen.findByRole("dialog", { name: "Limite de sandboxes ligadas" })
  expect(within(dialog).getByText("sbx-2")).toBeTruthy()
  expect(toast.error).not.toHaveBeenCalled()
  await userEvent.click(within(dialog).getByRole("button", { name: "Suspender Fila e continuar" }))
  await waitFor(() => expect(api.resumeSandbox).toHaveBeenCalledTimes(2))
  expect(api.suspendSandbox).toHaveBeenCalledWith("sbx-1")
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
})

it("a de outra pessoa diz de quem é e só é suspensa com confirmação", async () => {
  api.resumeSandbox.mockRejectedValueOnce(
    Object.assign(new Error("cheio"), {
      code: "team_running_limit",
      sandboxes: [
        { id: "sbx-1", title: "Fila" },
        { id: "sbx-2", title: "Busca", ownerName: "Bia" },
      ],
    })
  )
  await open(sandbox({ state: "suspended", teamId: "team-web" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Retomar" }))
  const dialog = await screen.findByRole("dialog", { name: "Limite de sandboxes ligadas do time" })
  expect(within(dialog).getByText("De Bia")).toBeVisible()
  const suspend = within(dialog).getByRole("button", { name: "Suspender Busca, de Bia, e continuar" })
  await userEvent.click(suspend)
  const confirm = within(dialog).getByRole("group", { name: "Suspender a sandbox de Bia?" })
  expect(confirm).toHaveTextContent("Suspender interrompe o que estiver rodando nela.")
  expect(within(confirm).getByRole("button", { name: "Manter ligada" })).toHaveFocus()
  await userEvent.click(within(confirm).getByRole("button", { name: "Manter ligada" }))
  expect(within(dialog).queryByRole("group")).toBeNull()
  expect(suspend).toHaveFocus()
  expect(api.suspendSandbox).not.toHaveBeenCalled()
  await userEvent.click(suspend)
  await userEvent.click(within(dialog).getByRole("button", { name: "Suspender mesmo assim" }))
  await waitFor(() => expect(api.resumeSandbox).toHaveBeenCalledTimes(2))
  expect(api.suspendSandbox).toHaveBeenCalledWith("sbx-2")
})

it("retoma mesmo com o time sem verba, e conta que ele já passou", async () => {
  api.getPolicy.mockResolvedValue({ ...policy({}), budget: { month: "2026-12", returnsOn: "2027-01-01" } })
  await open(sandbox({ state: "suspended", teamId: "team-web" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Retomar" }))
  await waitFor(() =>
    expect(toast.warning).toHaveBeenCalledWith("Retomada. O time já passou do orçamento de dezembro", expect.anything())
  )
  expect(api.resumeSandbox).toHaveBeenCalledWith("sbx-abc")
})

it("com o time no limite e nenhuma sua para suspender, diz o que fazer", async () => {
  api.resumeSandbox.mockRejectedValueOnce(Object.assign(new Error("cheio"), { code: "team_running_limit" }))
  await open(sandbox({ state: "suspended", teamId: "team-web" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Retomar" }))
  const dialog = await screen.findByRole("dialog", { name: "Limite de sandboxes ligadas do time" })
  expect(dialog).toHaveTextContent("Espere alguém liberar uma vaga")
  await userEvent.click(within(dialog).getByText("Fechar", { selector: "button" }))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
})

it("desiste de retomar no limite, e avisa se não pôde suspender a outra", async () => {
  api.resumeSandbox.mockRejectedValue(
    Object.assign(new Error("limite"), { code: "running_limit", sandboxes: [{ id: "sbx-1", title: "Fila" }] })
  )
  api.suspendSandbox.mockRejectedValue(new Error("sem permissão"))
  await open(sandbox({ state: "suspended" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Retomar" }))
  await userEvent.click(await screen.findByRole("button", { name: "Suspender Fila e continuar" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível suspender", { description: "sem permissão" })
  )
  expect(api.resumeSandbox).toHaveBeenCalledTimes(1)
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
})

it("sem o ambiente, retomar pelo menu também confirma, e apagar não promete enviar o trabalho", async () => {
  await open(sandbox({ state: "failed", connected: false, loss: "container", saveWip: true }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Retomar" }))
  await userEvent.click(await screen.findByRole("button", { name: "Recriar e retomar" }))
  await waitFor(() => expect(api.resumeSandbox).toHaveBeenCalledWith("sbx-abc"))

  await userEvent.click(await screen.findByRole("button", { name: "Ações" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Apagar sandbox" }))
  expect(within(await screen.findByRole("alertdialog")).getByText(/serão perdidos/)).toBeTruthy()
})

it("oferece a conta do time a quem tem uma só, se ela alcança o repositório", async () => {
  const robot = (only: string[]) => ({
    rules: { enabled: true, anyRepo: false },
    items: [{ ...account({ id: "con-robo", name: "Robô" }), teamId: "team-web", repositories: { all: false, only } }],
  })
  api.listConnections.mockResolvedValue([account()])
  api.listTeamAccounts.mockResolvedValue(robot(["gitlab.com/outro"]))
  await open(sandbox({ ...onGitLab, teamId: "team-web" }))
  await waitFor(() => expect(api.listTeamAccounts).toHaveBeenCalledWith("team-web"))
  expect(screen.queryByRole("menuitem", { name: "Trocar conta de código" })).toBeNull()
  cleanup()

  api.listTeamAccounts.mockResolvedValue(robot(["gitlab.com/g"]))
  await open(sandbox({ ...onGitLab, teamId: "team-web" }))
  expect(await screen.findByRole("menuitem", { name: "Trocar conta de código" })).toBeInTheDocument()
  cleanup()

  await open(sandbox({ ...onGitLab, teamId: "team-web", state: "provisioning" }))
  await screen.findAllByRole("menuitem")
  expect(screen.queryByRole("menuitem", { name: "Trocar conta de código" })).toBeNull()
})

it("mostra ao dono o custo da sandbox, buscado ao abrir", async () => {
  const session = { name: "s" } as SandboxView["sessions"][number]
  api.getSandboxCost.mockResolvedValue({ cost: 4_200_000, currency: "BRL" })
  renderWithQuery(
    <SandboxMenu sandbox={sandbox({ sessions: [session, session, session] })} trigger={<button>Ações</button>} />
  )
  expect(api.getSandboxCost).not.toHaveBeenCalled()
  await userEvent.click(screen.getByRole("button", { name: "Ações" }))
  expect(await screen.findByText("Custou 4,20 BRL até agora, em 3 sessões")).toBeVisible()
  cleanup()

  await open(sandbox({ sessions: [session] }))
  expect(await screen.findByText("Custou 4,20 BRL até agora")).toBeVisible()
  cleanup()

  api.getSandboxCost.mockResolvedValue({ cost: 1, currency: "BRL", keptDays: 400 })
  await open(sandbox())
  expect(await screen.findByText("Custou menos de 0,01 BRL nos últimos 400 dias")).toBeVisible()
  cleanup()

  api.getSandboxCost.mockResolvedValue({ cost: 0, currency: "BRL", unknownResources: true })
  await open(sandbox())
  expect(
    await screen.findByText(
      "Custou 0,00 BRL até agora. O custo real é maior: parte do tempo não tem os recursos registrados."
    )
  ).toBeVisible()
})

it("não fala em custo sem preço, nem a quem não é dono", async () => {
  await open(sandbox())
  await waitFor(() => expect(api.getSandboxCost).toHaveBeenCalledTimes(1))
  expect(screen.queryByText(/Custou/)).toBeNull()
  cleanup()
  await open(sandbox({ can: ["sandbox:view", "sandbox:suspend"] }))
  await screen.findByRole("menuitem", { name: "Suspender" })
  expect(api.getSandboxCost).toHaveBeenCalledTimes(1)
})

it("passar adiante só some quando a política não deixa, e desligada diz o motivo", async () => {
  api.getHandoff.mockResolvedValue({ policy: { handoff: { value: true } } })
  await open(sandbox())
  await userEvent.click(await screen.findByRole("menuitem", { name: "Passar adiante" }))
  expect(await screen.findByRole("dialog", { name: "Passar adiante" })).toBeTruthy()
  cleanup()

  await open(sandbox({ state: "suspended" }))
  expect(await screen.findByRole("menuitem", { name: /Passar adiante\s*Retome a sandbox/ })).toHaveAttribute(
    "aria-disabled",
    "true"
  )
  cleanup()

  await open(sandbox({ repoUrl: "" }))
  expect(screen.queryByRole("menuitem", { name: /Passar adiante/ })).toBeNull()
  cleanup()

  api.getHandoff.mockResolvedValue({ policy: { handoff: { value: false } } })
  await open(sandbox())
  await waitFor(() => expect(screen.queryByRole("menuitem", { name: /Passar adiante/ })).toBeNull())
})

it("com uma oferta esperando, a desligada ainda deixa cancelar, e apagar avisa", async () => {
  api.getHandoff.mockResolvedValue({ policy: { handoff: { value: true } }, offer: { name: "Bia" } })
  await open(sandbox({ state: "suspended" }))
  expect(await screen.findByRole("menuitem", { name: /Esperando Bia/ })).not.toHaveAttribute("aria-disabled", "true")
  await userEvent.click(screen.getByRole("menuitem", { name: "Apagar sandbox" }))
  expect(await screen.findByText(/A oferta do trabalho a Bia é cancelada/)).toBeTruthy()
})

it("abre o passo a passo do editor, e some com a regra desligada", async () => {
  const state = (value: boolean) => ({
    allowed: { value, origin: "organization" },
    seconds: { value: 3600, origin: "installation" },
    limit: 4,
    accesses: [],
  })
  api.getSandboxEditors.mockResolvedValue(state(true))
  await open(sandbox())
  await userEvent.click(await screen.findByRole("menuitem", { name: "Abrir no editor" }))
  expect(await screen.findByRole("dialog", { name: "Abrir no editor" })).toBeTruthy()
  cleanup()

  api.getSandboxEditors.mockResolvedValue(state(false))
  await open(sandbox())
  await screen.findByRole("menuitem", { name: "Renomear" })
  expect(screen.queryByRole("menuitem", { name: /editor/ })).toBeNull()
  cleanup()

  // A de outra pessoa nem pergunta.
  api.getSandboxEditors.mockClear()
  await open(sandbox({ can: ["sandbox:view"] }))
  expect(api.getSandboxEditors).not.toHaveBeenCalled()
})
