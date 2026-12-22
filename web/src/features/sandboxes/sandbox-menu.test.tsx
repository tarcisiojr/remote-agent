import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { account, OWNER_CAN, PERSONAL_ACCOUNT, TEAM_WEB, renderWithQuery } from "@/test/render"
import type { Me } from "@/lib/api"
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
    listBlueprints: vi.fn(),
    getOrganization: vi.fn(),
    listTeams: vi.fn(),
    listConnections: vi.fn(),
    matchConnection: vi.fn(),
    setSandboxConnection: vi.fn(),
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

it("diz o que fazer quando a conta foi apagada e não há outra", async () => {
  api.matchConnection.mockResolvedValue({ connectionId: "", reason: "not_connected", candidates: [] })
  await open(sandbox(onGitLab))
  await userEvent.click(await screen.findByRole("menuitem", { name: "Trocar conta de código" }))
  expect(await screen.findByText(/nenhuma outra é deste servidor/)).toBeTruthy()
  expect(screen.getByRole("button", { name: "Salvar" })).toBeDisabled()
})
