import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type SessionShare, type SessionShares, type TeamMember } from "@/lib/api"
import { LoginWatch } from "@/features/auth/login-watch"
import { effectiveSharing } from "@/lib/sharing"
import { renderWithQuery, TEAM_WEB } from "@/test/render"
import { ControlStrip } from "./control-strip"
import { LoginNotice } from "./login-notice"
import { SharePopover } from "./share-popover"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getSessionShares: vi.fn(),
    shareSession: vi.fn(),
    setShareAccess: vi.fn(),
    stopSharing: vi.fn(),
    stopShare: vi.fn(),
    giveControl: vi.fn(),
    takeControl: vi.fn(),
    touchLogin: vi.fn(),
    getLoginTime: vi.fn(),
    listTeamMembers: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn(), info: vi.fn(), warning: vi.fn(), dismiss: vi.fn() },
}))
vi.mock("sonner", () => ({ toast }))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

const now = new Date(2026, 11, 22, 14, 0)
const until = new Date(2026, 11, 22, 16, 0).toISOString()
const share = (p: Partial<SessionShare> = {}): SessionShare => ({
  id: "shr1",
  userId: "duda",
  name: "Duda",
  email: "duda@x.com",
  teamId: TEAM_WEB.id,
  level: "watch",
  byName: true,
  changes: false,
  attachments: false,
  expiresAt: until,
  watching: false,
  ...p,
})
const member = (userId: string, name: string): TeamMember => ({
  userId,
  name,
  email: `${userId}@x.com`,
  role: "member",
})
const overview = (shares: SessionShare[] = [], organization = {}): SessionShares => ({
  policy: effectiveSharing(organization),
  shares,
  suggestions: [],
  attachmentsOutdated: false,
  ports: [],
})

beforeEach(() => {
  vi.resetAllMocks()
  api.getSessionShares.mockResolvedValue(overview())
  api.listTeamMembers.mockResolvedValue([member("ana", "Ana"), member("duda", "Duda"), member("bia", "Bia")])
  api.stopShare.mockResolvedValue(undefined)
  api.stopSharing.mockResolvedValue(undefined)
})

const button = (name: string | RegExp = "Compartilhar") => screen.findByRole("button", { name })

async function open(teamIds: string[] = [], teams = [TEAM_WEB]) {
  renderWithQuery(<SharePopover sandboxId="sbx-1" session="fix" teamIds={teamIds} now={now} />, { teams })
  await userEvent.click(await button(/^Compartilhar/))
  return within(await screen.findByRole("dialog", { name: "Compartilhar sessão" }))
}

async function choose(panel: ReturnType<typeof within>, field: string, option: string) {
  await userEvent.click(await panel.findByLabelText(field))
  await userEvent.click(await screen.findByRole("option", { name: option }))
}

it("convida uma pessoa do time, por duas horas, e avisa dos segredos", async () => {
  api.shareSession.mockResolvedValue([share()])
  const panel = await open()
  expect(await panel.findByText(/Senhas, códigos de login e chaves/)).toBeTruthy()
  expect(panel.getByRole("button", { name: "Compartilhar" })).toBeDisabled()
  await userEvent.click(panel.getByLabelText("Quem pode acompanhar"))
  expect((await screen.findAllByRole("option")).map((o) => o.textContent)).toEqual(["Bia", "Duda", "Todos do time Web"])
  await userEvent.click(screen.getByRole("option", { name: "Duda" }))
  api.getSessionShares.mockResolvedValue(overview([share()]))
  await userEvent.click(panel.getByRole("button", { name: "Compartilhar" }))
  expect(api.shareSession).toHaveBeenCalledWith("sbx-1", "fix", { email: "duda@x.com", seconds: 7200, level: "watch" })
  expect(await panel.findByText("Até 16:00")).toBeTruthy()
  expect(toast.success).toHaveBeenCalledWith("Duda já pode acompanhar")
})

it("convida o time todo com outro prazo e mostra a recusa", async () => {
  api.shareSession.mockRejectedValue(new ApiError(422, "validation_failed", "ninguém deste time pode"))
  const panel = await open()
  await choose(panel, "Quem pode acompanhar", "Duda")
  expect(panel.queryByText(/Quem administra a plataforma fica de fora/)).toBeNull()
  await choose(panel, "Quem pode acompanhar", "Todos do time Web")
  expect(panel.getByText(/Quem administra a plataforma fica de fora/)).toBeTruthy()
  await choose(panel, "Por quanto tempo", "30 minutos")
  await userEvent.click(panel.getByRole("button", { name: "Compartilhar" }))
  expect(api.shareSession).toHaveBeenCalledWith("sbx-1", "fix", { teamId: "team-web", seconds: 1800, level: "watch" })
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("o e-mail só aparece quando a política deixa sair do time", async () => {
  api.getSessionShares.mockResolvedValue(overview([], { outsideTeam: true }))
  api.shareSession.mockResolvedValue([share(), share({ id: "shr2" })])
  const panel = await open([], [])
  await userEvent.type(await panel.findByLabelText("E-mail"), " eva@x.com ")
  await userEvent.click(panel.getByRole("button", { name: "Compartilhar" }))
  expect(api.shareSession).toHaveBeenCalledWith("sbx-1", "fix", { email: "eva@x.com", seconds: 7200, level: "watch" })
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("2 pessoas já podem acompanhar"))
})

it("explica quando não há quem convidar", async () => {
  const outro = await open(["team-outro"])
  expect(await outro.findByText(/não há ninguém para convidar/)).toBeTruthy()
  expect(api.listTeamMembers).not.toHaveBeenCalled()
})

it("explica quando a equipe não carregou", async () => {
  api.listTeamMembers.mockRejectedValue(new Error("fora"))
  expect(await (await open()).findByText(/Não foi possível carregar/)).toBeTruthy()
})

it("com a regra desligada, só deixa parar", async () => {
  api.getSessionShares.mockResolvedValue(overview([share()], { watch: false }))
  const panel = await open()
  expect(await panel.findByText("A organização não deixa compartilhar sessões.")).toBeTruthy()
  expect(panel.queryByLabelText("Por quanto tempo")).toBeNull()
  expect(panel.getByRole("button", { name: "Parar de compartilhar com Duda" })).toBeTruthy()
})

it("mostra quem está vendo, avisa uma vez e encerra um ou todos", async () => {
  api.getSessionShares.mockResolvedValue(overview([share({ watching: true }), share({ id: "shr2", name: "Bia" })]))
  const panel = await open()
  expect(toast.info).toHaveBeenCalledExactlyOnceWith("Duda está acompanhando", expect.anything())
  expect(await button("Compartilhar: Duda está acompanhando")).toBeTruthy()
  expect(panel.getByText("Acompanhando, até 16:00")).toBeTruthy()
  await userEvent.click(panel.getByRole("button", { name: "Parar de compartilhar com Duda" }))
  expect(api.stopShare).toHaveBeenCalledWith("sbx-1", "shr1")
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Duda não vê mais a sessão"))
  await waitFor(() => expect(panel.getByRole("button", { name: "Parar com todos" })).toBeEnabled())
  await userEvent.click(panel.getByRole("button", { name: "Parar com todos" }))
  expect(api.stopSharing).toHaveBeenCalledWith("sbx-1", "fix")
  expect(toast.info).toHaveBeenCalledOnce()
})

it("junto do login, diz quem pode ver o código e deixa parar", async () => {
  api.getSessionShares.mockResolvedValue(overview([share()]))
  renderWithQuery(<LoginNotice sandboxId="sbx-1" session="fix" />)
  expect(await screen.findByText("Duda pode ver o link e o código de login nesta tela.")).toBeTruthy()
  api.getSessionShares.mockResolvedValue(overview())
  await userEvent.click(await button("Parar de compartilhar"))
  expect(api.stopSharing).toHaveBeenCalledWith("sbx-1", "fix")
  await waitFor(() => expect(screen.queryByRole("status")).toBeNull())
})

it("convida para sugerir, dizendo que nada chega ao agente sem aceitar", async () => {
  api.shareSession.mockResolvedValue([share({ level: "suggest" })])
  const panel = await open()
  await choose(panel, "Quem pode acompanhar", "Duda")
  expect(panel.getByLabelText("O que a pessoa pode fazer")).toHaveTextContent("Só ver")
  expect(panel.getByText("Vê a tela ao vivo e não digita.")).toBeTruthy()
  await choose(panel, "O que a pessoa pode fazer", "Ver e sugerir")
  expect(panel.getByLabelText("O que a pessoa pode fazer")).toHaveAccessibleDescription(
    "Vê a tela e escreve sugestões. Nada chega ao agente sem você aceitar."
  )
  await userEvent.click(panel.getByRole("button", { name: "Compartilhar" }))
  expect(api.shareSession).toHaveBeenCalledWith("sbx-1", "fix", {
    email: "duda@x.com",
    seconds: 7200,
    level: "suggest",
  })
})

it("troca o nível de quem já tem acesso, até o mesmo horário", async () => {
  api.shareSession.mockResolvedValue([share()])
  api.getSessionShares.mockResolvedValue(
    overview([share(), share({ id: "shr2", name: "Bia", email: "bia@x.com", level: "suggest" })])
  )
  const panel = await open()
  expect(await panel.findAllByText("Pode sugerir")).toHaveLength(1)
  await userEvent.click(panel.getByRole("button", { name: "Deixar Duda sugerir" }))
  expect(api.shareSession).toHaveBeenLastCalledWith("sbx-1", "fix", {
    email: "duda@x.com",
    level: "suggest",
  })
  await waitFor(() => expect(toast.success).toHaveBeenLastCalledWith("Duda agora pode sugerir"))
  await userEvent.click(panel.getByRole("button", { name: "Deixar Bia só ver" }))
  expect(api.shareSession).toHaveBeenLastCalledWith("sbx-1", "fix", {
    email: "bia@x.com",
    level: "watch",
  })
  await waitFor(() => expect(toast.success).toHaveBeenLastCalledWith("Bia agora só vê a sessão"))
})

it("com sugerir desligado, não oferece o nível nem a troca", async () => {
  api.getSessionShares.mockResolvedValue(overview([share({ level: "suggest" })], { suggest: false }))
  const panel = await open()
  expect(await panel.findByText(/^Vê a tela ao vivo e não digita. Senhas/)).toBeTruthy()
  expect(panel.queryByLabelText("O que a pessoa pode fazer")).toBeNull()
  expect(panel.queryByText("Pode sugerir")).toBeNull()
  expect(panel.queryByRole("button", { name: /^Deixar/ })).toBeNull()
})

it("dá o controle a quem está vendo, depois de dizer o que isso significa", async () => {
  api.giveControl.mockResolvedValue({ expiresAt: until, connected: false })
  api.getSessionShares.mockResolvedValue(
    overview([share({ watching: true }), share({ id: "shr2", name: "Bia", watching: false })], { drive: true })
  )
  await open()
  await userEvent.click(await button("Dar o controle a Duda"))
  expect(screen.queryByRole("button", { name: "Dar o controle a Bia" })).toBeNull()
  expect(screen.getByText("Só dá para dar o controle a quem está vendo.")).toBeTruthy()
  const dialog = await screen.findByRole("alertdialog", { name: "Dar o controle a Duda?" })
  expect(dialog).toHaveTextContent("publicar com as suas contas")
  expect(dialog).toHaveTextContent("não se desfaz")
  expect(dialog).toHaveTextContent("passar 5 minutos sem usar a plataforma, encerra o controle")
  expect(api.giveControl).not.toHaveBeenCalled()
  await userEvent.click(within(dialog).getByRole("button", { name: "Dar o controle" }))
  expect(api.giveControl).toHaveBeenCalledWith("sbx-1", "shr1", 900)
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
})

it.each([
  ["a regra desligada", {}, {}],
  ["quem é de fora do time", { drive: true, outsideTeam: true }, { teamId: undefined }],
])("não oferece o controle com %s", async (_, organization, guest) => {
  api.getSessionShares.mockResolvedValue(overview([share({ watching: true, ...guest })], organization))
  await open()
  expect(await button("Parar de compartilhar com Duda")).toBeTruthy()
  expect(screen.queryByRole("button", { name: /Dar o controle/ })).toBeNull()
})

it("mostra quem está no controle, dá mais tempo, retoma e avisa quando volta", async () => {
  const control = { expiresAt: new Date(2026, 11, 22, 14, 5).toISOString(), connected: true }
  api.getSessionShares.mockResolvedValue(overview([share({ watching: true, control })], { drive: true }))
  api.giveControl.mockResolvedValue(control)
  api.takeControl.mockResolvedValue(undefined)
  renderWithQuery(<ControlStrip sandboxId="sbx-1" session="fix" now={now} />)
  expect(await screen.findByRole("status")).toHaveTextContent("Duda está no controle até 14:05. Digite para retomar.")
  await userEvent.click(await button("Mais tempo"))
  expect(api.giveControl).toHaveBeenCalledWith("sbx-1", "shr1", 900)
  api.getSessionShares.mockResolvedValue(overview([share({ watching: true })], { drive: true }))
  await userEvent.click(await button("Retomar o controle"))
  expect(api.takeControl).toHaveBeenCalledWith("sbx-1", "shr1")
  await waitFor(() => expect(screen.queryByRole("status")).toBeNull())
  expect(toast.info).toHaveBeenCalledWith("O controle da sessão voltou para você", {
    description: "Confira o que Duda fez. Na dúvida, troque as senhas e chaves que a sandbox alcança.",
  })
})

it.each([
  ["antes de a pessoa assumir", false, "Pode assumir o controle até 14:15"],
  ["depois", true, "No controle, até 14:15"],
])("a lista diz quem está no controle, %s", async (_, connected, text) => {
  const control = { expiresAt: new Date(2026, 11, 22, 14, 15).toISOString(), connected }
  api.getSessionShares.mockResolvedValue(overview([share({ watching: true, control })], { drive: true }))
  await open()
  expect(await screen.findByText(text)).toBeTruthy()
})

it("antes de a pessoa assumir, a faixa só oferece cancelar, e cancelar não avisa nada", async () => {
  const control = { expiresAt: new Date(2026, 11, 22, 14, 15).toISOString(), connected: false }
  api.getSessionShares.mockResolvedValue(overview([share({ watching: true, control })], { drive: true }))
  api.takeControl.mockResolvedValue(undefined)
  toast.info.mockClear()
  renderWithQuery(<ControlStrip sandboxId="sbx-1" session="fix" now={now} />)
  const strip = await screen.findByRole("status")
  expect(strip).toHaveTextContent("Duda pode assumir o controle até 14:15.")
  expect(strip).not.toHaveTextContent("Digite para retomar")
  api.getSessionShares.mockResolvedValue(overview([share({ watching: true })], { drive: true }))
  await userEvent.click(await button("Cancelar"))
  await waitFor(() => expect(screen.queryByRole("status")).toBeNull())
  expect(toast.info).not.toHaveBeenCalled()
})

it("pergunta se o dono está ali, e a resposta não vai para o terminal", async () => {
  const control = { expiresAt: new Date(2026, 11, 22, 14, 15).toISOString(), connected: true, idleIn: 61 }
  const list = (idleIn: number) =>
    overview([share({ watching: true, control: { ...control, idleIn } })], { drive: true })
  api.getSessionShares.mockResolvedValue(list(61))
  api.touchLogin.mockRejectedValueOnce(new Error("sem rede")).mockResolvedValue({ endsIn: 1, idleSeconds: 0 })
  const typed = vi.fn()
  renderWithQuery(
    <>
      <textarea aria-label="terminal" onKeyDown={typed} />
      <ControlStrip sandboxId="sbx-1" session="fix" now={now} />
    </>
  )
  await screen.findByRole("status")
  screen.getByLabelText("terminal").focus()
  expect(screen.queryByRole("alertdialog")).toBeNull()
  api.getSessionShares.mockResolvedValue(list(60))
  const dialog = await screen.findByRole("alertdialog", { name: "Você ainda está aí?" }, { timeout: 4000 })
  expect(dialog).toHaveTextContent("Duda está digitando nesta sessão com as suas contas.")
  const here = within(dialog).getByRole("button", { name: "Estou aqui" })
  await waitFor(() => expect(here).toHaveFocus())
  await userEvent.keyboard("{Enter}") // sem rede: a pergunta fica
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(screen.getByRole("alertdialog")).toBeTruthy()
  api.getSessionShares.mockResolvedValue(list(300))
  await userEvent.keyboard("{Enter}")
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  await waitFor(() => expect(screen.getByText("Quem conduz: Duda")).toHaveFocus())
  expect(typed).not.toHaveBeenCalled()
  expect(api.takeControl).not.toHaveBeenCalled()
})

/** O terminal, a faixa e a vigia do login, que conta cada tecla como uso: a lista seguinte já vem renovada. */
async function asked(idleIn = 20) {
  const control = { expiresAt: new Date(2026, 11, 22, 14, 15).toISOString(), connected: true }
  const list = (left: number) =>
    overview([share({ watching: true, control: { ...control, idleIn: left } })], { drive: true })
  const time = { endsIn: 43_200, idleSeconds: 0 }
  api.getLoginTime.mockResolvedValue(time)
  api.getSessionShares.mockResolvedValue(list(300))
  api.touchLogin.mockImplementation(async () => {
    api.getSessionShares.mockResolvedValue(list(300))
    return time
  })
  const typed = vi.fn()
  renderWithQuery(
    <>
      <LoginWatch entering={false} onEnterAgain={vi.fn()} />
      <textarea aria-label="terminal" onKeyDown={typed} />
      <ControlStrip sandboxId="sbx-1" session="fix" now={now} />
    </>
  )
  await screen.findByRole("status")
  screen.getByLabelText("terminal").focus()
  api.getSessionShares.mockResolvedValue(list(idleIn))
  const dialog = await screen.findByRole("alertdialog", {}, { timeout: 4000 })
  await waitFor(() => expect(within(dialog).getByRole("button", { name: "Estou aqui" })).toHaveFocus())
  return { dialog, typed, list }
}
const gone = () => waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull(), { timeout: 4000 })

it("chegar aos botões com o Tab não fecha a pergunta", async () => {
  const { dialog } = await asked()
  await userEvent.keyboard("{Shift>}{Tab}{/Shift}")
  expect(api.touchLogin).toHaveBeenCalled()
  await waitFor(() => expect(dialog).toHaveTextContent("Se você se afastar"), { timeout: 4000 })
  const take = within(dialog).getByRole("button", { name: "Retomar o controle" })
  expect(take).toHaveFocus()
  api.takeControl.mockImplementation(async () => {
    api.getSessionShares.mockResolvedValue(overview([share({ watching: true })], { drive: true }))
  })
  await userEvent.keyboard("{Enter}")
  expect(api.takeControl).toHaveBeenCalledWith("sbx-1", "shr1")
  await gone()
  await waitFor(() => expect(screen.getByText("Ninguém mais conduz a sessão")).toHaveFocus())
})

it("o Esc também responde", async () => {
  await asked()
  await userEvent.keyboard("{Escape}")
  await gone()
  expect(api.takeControl).not.toHaveBeenCalled()
})

it("no corte com a pergunta aberta, o foco não volta ao terminal", async () => {
  const { typed } = await asked()
  api.getSessionShares.mockResolvedValue(overview([share({ watching: true })], { drive: true }))
  await gone()
  await waitFor(() => expect(screen.getByText("Ninguém mais conduz a sessão")).toHaveFocus())
  await userEvent.keyboard("{Enter}")
  expect(typed).not.toHaveBeenCalled()
})

it("respondida em outra aba, a pergunta some desta", async () => {
  const { list } = await asked()
  vi.spyOn(document, "hasFocus").mockReturnValue(false)
  api.getSessionShares.mockResolvedValue(list(299))
  await gone()
  vi.mocked(document.hasFocus).mockRestore()
})

it("mostra e tira as mudanças e os anexos de uma pessoa, dizendo antes o que ela verá", async () => {
  api.getSessionShares.mockResolvedValue(overview([share()], { attachments: true }))
  api.setShareAccess.mockResolvedValue(undefined)
  const panel = await open()
  await userEvent.click(await panel.findByRole("button", { name: "Mudanças e anexos para Duda: não vê" }))
  const changes = panel.getByRole("switch", { name: "Mudanças para Duda" })
  const files = panel.getByRole("switch", { name: "Anexos para Duda" })
  expect(changes).not.toBeChecked()
  expect(changes).toHaveAccessibleDescription(
    /da sandbox inteira, também os das outras sessões, com o que não foi commitado.*\.env/
  )
  expect(files).toHaveAccessibleDescription(
    /programa da sandbox também pode pôr arquivos ali. Confira se há senhas ou chaves/
  )
  api.getSessionShares.mockResolvedValue(overview([share({ changes: true })], { attachments: true }))
  await userEvent.click(changes)
  expect(api.setShareAccess).toHaveBeenLastCalledWith("sbx-1", "fix", {
    shareId: "shr1",
    changes: true,
  })
  expect(await panel.findByRole("button", { name: "Mudanças e anexos para Duda: só mudanças" })).toBeTruthy()
  api.setShareAccess.mockRejectedValue(new ApiError(403, "access_not_offered", "o time não deixa"))
  await userEvent.click(panel.getByRole("switch", { name: "Anexos para Duda" }))
  expect(toast.error).toHaveBeenCalledWith("Não foi possível mudar o que o convite mostra", {
    description: "o time não deixa",
  })
})

it("numa sandbox antiga, diz por que não dá para mostrar os anexos, e deixa desligar", async () => {
  const old = { ...overview([share()], { attachments: true }), attachmentsOutdated: true }
  api.getSessionShares.mockResolvedValue(old)
  const panel = await open()
  await userEvent.click(await panel.findByRole("button", { name: "Mudanças e anexos para Duda: não vê" }))
  const files = panel.getByRole("switch", { name: "Anexos para Duda" })
  expect(files).toHaveAttribute("aria-disabled", "true")
  expect(files).toHaveAccessibleDescription(/de antes deste recurso e não mostra anexos/)
  expect(panel.getByRole("switch", { name: "Mudanças para Duda" })).not.toHaveAttribute("aria-disabled", "true")
})

it("só oferece o que a política deixa", async () => {
  api.getSessionShares.mockResolvedValue(overview([share({ changes: true })]))
  const panel = await open()
  await userEvent.click(await panel.findByRole("button", { name: "Mudanças para Duda: vê" }))
  expect(panel.queryByRole("switch", { name: /Anexos/ })).toBeNull()
})

it("sem nada a oferecer, não fala do assunto", async () => {
  api.getSessionShares.mockResolvedValue(overview([share()], { changes: false }))
  const panel = await open()
  await panel.findByText("Até 16:00")
  expect(panel.queryByRole("button", { name: /Mudanças/ })).toBeNull()
})

it("muda de uma vez para quem veio pelo time, e deixa quem foi convidado pelo nome", async () => {
  const bia = share({ id: "shr2", userId: "bia", name: "Bia", byName: false })
  const caio = share({ id: "shr3", userId: "caio", name: "Caio", byName: false, changes: true })
  api.getSessionShares.mockResolvedValue(overview([share(), bia, caio]))
  const panel = await open()
  await userEvent.click(await panel.findByRole("button", { name: "Mudanças para todos do time Web: alguns veem" }))
  await userEvent.click(panel.getByRole("switch", { name: "Mudanças para todos do time Web" }))
  expect(api.setShareAccess.mock.calls).toEqual([["sbx-1", "fix", { teamId: TEAM_WEB.id, changes: true }]])
})

it("abre o preview de uma porta, dizendo antes o que isso dá, e fecha", async () => {
  const offer = { preview: true }
  const withPorts = (shares: SessionShare[], ports: number[]) => ({ ...overview(shares, offer), ports })
  api.getSessionShares.mockResolvedValue(withPorts([share()], [3000, 5173]))
  api.setShareAccess.mockResolvedValue(undefined)
  const panel = await open()
  await userEvent.click(await panel.findByRole("button", { name: "Mudanças e preview para Duda: não vê" }))
  const port = panel.getByRole("combobox", { name: "Preview para Duda" })
  expect(port).toHaveTextContent("Desligado")
  expect(port).toHaveAccessibleDescription(/como você usaria: ela roda na sandbox, com tudo o que a sandbox alcança/)
  // Entre uma consulta e outra, a aplicação caiu: a escolha continua visível.
  api.getSessionShares.mockResolvedValue(withPorts([share({ previewPort: 5173 })], [3000]))
  await choose(panel, "Preview para Duda", "Porta 5173")
  expect(api.setShareAccess).toHaveBeenLastCalledWith("sbx-1", "fix", { shareId: "shr1", previewPort: 5173 })
  expect(await panel.findByRole("button", { name: "Mudanças e preview para Duda: só preview" })).toBeTruthy()
  expect(panel.getByRole("combobox", { name: "Preview para Duda" })).toHaveTextContent("Porta 5173, fora do ar")
  await choose(panel, "Preview para Duda", "Desligado")
  expect(api.setShareAccess).toHaveBeenLastCalledWith("sbx-1", "fix", { shareId: "shr1", previewPort: 0 })
})

it("sem porta aberta, diz o que fazer para escolher uma", async () => {
  api.getSessionShares.mockResolvedValue(overview([share()], { preview: true }))
  const panel = await open()
  await userEvent.click(await panel.findByRole("button", { name: "Mudanças e preview para Duda: não vê" }))
  expect(panel.getByText(/Nenhuma porta aberta agora/)).toBeTruthy()
  expect(panel.queryByRole("combobox", { name: "Preview para Duda" })).toBeNull()
})

it("no time, diz quando cada pessoa tem uma porta", async () => {
  const bia = share({ id: "shr2", userId: "bia", name: "Bia", byName: false, previewPort: 3000 })
  const caio = share({ id: "shr3", userId: "caio", name: "Caio", byName: false, previewPort: 5173 })
  const all = { attachments: true, preview: true }
  api.getSessionShares.mockResolvedValue({ ...overview([bia, caio], all), ports: [3000, 5173] })
  api.setShareAccess.mockResolvedValue(undefined)
  const panel = await open()
  await userEvent.click(
    await panel.findByRole("button", { name: "Mudanças, anexos e preview para todos do time Web: só preview" })
  )
  const port = panel.getByRole("combobox", { name: "Preview para todos do time Web" })
  expect(port).toHaveTextContent("Cada pessoa com a sua")
  await choose(panel, "Preview para todos do time Web", "Porta 3000")
  expect(api.setShareAccess).toHaveBeenLastCalledWith("sbx-1", "fix", { teamId: TEAM_WEB.id, previewPort: 3000 })
})
