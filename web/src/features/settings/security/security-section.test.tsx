import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Organization, Policy, Team } from "@/lib/api"
import { effectiveRules } from "@/lib/security"
import { ADMIN_CAN, policy, renderWithQuery, TEAM_WEB } from "@/test/render"
import { SecuritySection } from "./security-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listTeams: vi.fn(),
    getOrganization: vi.fn(),
    getPolicy: vi.fn(),
    countDockerSandboxes: vi.fn(),
    countWebEditors: vi.fn(),
    setOrganization: vi.fn(),
    updateTeam: vi.fn(),
    listImageExceptions: vi.fn(),
    listBlueprints: vi.fn(),
    getImageSecurity: vi.fn(),
    getImageCleanup: vi.fn(),
    getApiTokenPolicy: vi.fn(),
    listChatAccounts: vi.fn(),
  },
  toast: { error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

let organization: Organization
let team: Team

const BRANCH = "Proteger o branch padrão"
const admin = { can: ADMIN_CAN }

beforeEach(() => {
  vi.clearAllMocks()
  organization = { name: "Acme", revision: "o1", policy: { maintainersEdit: false } }
  team = {
    id: "team-web",
    name: "Web",
    revision: "t1",
    members: 2,
    can: ["team:edit"],
    policy: { maintainersEdit: true },
  }
  api.listTeams.mockImplementation(async () => [team])
  api.getOrganization.mockImplementation(async () => organization)
  api.getPolicy.mockImplementation(async (id?: string): Promise<Policy> => ({
    ...policy(),
    ...effectiveRules(organization.policy, id ? team.policy : undefined),
  }))
  api.countDockerSandboxes.mockResolvedValue(0)
  api.countWebEditors.mockResolvedValue({ editors: 0 })
  api.getApiTokenPolicy.mockResolvedValue({ enabled: true, maxDays: 90, loginDays: 30 })
  api.listChatAccounts.mockResolvedValue({ items: [], content: false })
  api.listImageExceptions.mockResolvedValue([])
  api.listBlueprints.mockResolvedValue([])
  api.getImageSecurity.mockRejectedValue(new Error("fora do ar"))
  api.getImageCleanup.mockResolvedValue({ supported: false, mode: "off", waitDays: 7, leftovers: [], totalBytes: 0 })
  api.setOrganization.mockImplementation(async (o: Organization) => (organization = { ...o, revision: "o2" }))
  api.updateTeam.mockImplementation(async (_: string, t: Partial<Team>) => (team = { ...team, ...t, revision: "t2" }))
})

const open = (me = {}) => {
  const onOpen = vi.fn()
  renderWithQuery(<SecuritySection onOpen={onOpen} />, me)
  return onOpen
}
const choose = async (field: string, option: string | RegExp) => {
  await userEvent.click(await screen.findByLabelText(field))
  await userEvent.click(await screen.findByRole("option", { name: option }))
}
const row = (label: string) => within(screen.getByText(label).closest("li")!)

it("a organização fecha na hora, e afrouxa só depois de ler o risco", async () => {
  open(admin)
  await screen.findByLabelText(BRANCH)
  expect(row(BRANCH).getByText("Padrão da plataforma")).toBeTruthy()
  expect(screen.queryByText("Mais aberto do que numa instalação nova")).toBeNull()

  await choose(BRANCH, "Desligado")
  expect(await screen.findByText(/Uma issue mal-intencionada/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  expect(api.setOrganization).not.toHaveBeenCalled()

  await choose(BRANCH, "Desligado")
  await userEvent.click(await screen.findByRole("button", { name: "Deixar mais aberta" }))
  await waitFor(() =>
    expect(api.setOrganization).toHaveBeenCalledWith({
      name: "Acme",
      revision: "o1",
      policy: { maintainersEdit: false, git: { protectDefault: "off" } },
    })
  )
  expect(await screen.findByText("Mais aberto do que numa instalação nova")).toBeTruthy()
  expect(row(BRANCH).getByText("Definido pela organização")).toBeTruthy()

  await choose(BRANCH, "Padrão (em todas as sandboxes)")
  await waitFor(() => expect(api.setOrganization).toHaveBeenCalledTimes(2))
  expect(organization.policy.git).toEqual({ protectDefault: undefined })
})

it("proibir é na hora, e permitir de novo pede confirmação", async () => {
  api.countDockerSandboxes.mockResolvedValue(3)
  open(admin)
  expect(await screen.findByText("3 sandboxes com Docker hoje.")).toBeTruthy()
  await choose("Docker", "Proibido")
  expect(await screen.findByText("3 sandboxes de antes continuam com Docker.")).toBeTruthy()
  await waitFor(() => expect(organization.policy.sandbox).toEqual({ docker: false }))
  await waitFor(() => expect(screen.getByLabelText("Docker")).toBeEnabled())
  await choose("Docker", "Padrão (permitido)")
  expect(await screen.findByText(/poderão rodar containers/)).toBeTruthy()
})

it("proibir o editor no navegador mostra, antes, quantos ele encerra", async () => {
  organization.policy.sandbox = { webEditor: true }
  api.countWebEditors.mockResolvedValue({ editors: 1 })
  open(admin)
  expect(await screen.findByText("1 editor aberto agora.")).toBeTruthy()
  api.countWebEditors.mockResolvedValue({ editors: 2 })
  await choose("Editor no navegador", "Padrão (proibido)")
  const dialog = within(await screen.findByRole("alertdialog"))
  expect(await dialog.findByText(/2 editores abertos agora\. Os editores abertos são encerrados na hora/)).toBeTruthy()
  expect(api.setOrganization).not.toHaveBeenCalled()
  await userEvent.click(dialog.getByRole("button", { name: "Cancelar" }))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  await choose("Editor no navegador", "Padrão (proibido)")
  await userEvent.click(await screen.findByRole("button", { name: "Proibir e encerrar" }))
  await waitFor(() => expect(organization.policy.sandbox).toEqual({ webEditor: undefined }))

  await waitFor(() => expect(screen.getByLabelText("Editor no navegador")).toBeEnabled())
  await choose("Editor no navegador", "Permitido")
  expect(await screen.findByText(/sem os segredos nem os logins da sandbox/)).toBeTruthy()
})

it("diz o que falta na instalação para o editor no navegador, e quando não contou", async () => {
  api.countWebEditors.mockResolvedValue({ editors: 0, missing: "domain" })
  open(admin)
  expect(await screen.findByText(/^Falta o domínio de preview/)).toBeTruthy()
})

it("acrescenta um branch e tira depois de confirmar; recusado, o texto fica", async () => {
  open(admin)
  const field = await screen.findByLabelText("Outros branches protegidos")
  api.setOrganization.mockRejectedValueOnce(new Error("não é um nome de branch"))
  await userEvent.type(field, "release/*{Enter}")
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível salvar a regra", {
      description: "não é um nome de branch",
    })
  )
  expect(field).toHaveValue("release/*")
  await waitFor(() => expect(screen.getByRole("button", { name: "Proteger" })).toBeEnabled())
  await userEvent.click(screen.getByRole("button", { name: "Proteger" }))
  await waitFor(() => expect(field).toHaveValue(""))
  await userEvent.click(await screen.findByRole("button", { name: "Tirar release/*" }))
  expect(await screen.findByText(/publicar direto em release\/\*/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  await waitFor(() => expect(screen.getByRole("button", { name: "Tirar release/*" })).toHaveFocus())
  await userEvent.click(screen.getByRole("button", { name: "Tirar release/*" }))
  await userEvent.click(await screen.findByRole("button", { name: "Deixar mais aberta" }))
  await waitFor(() => expect(organization.policy.git?.protected).toEqual([]))
  // O botão sumiu com o branch: o foco segue no campo, e não no começo da página.
  await waitFor(() => expect(screen.queryByRole("button", { name: "Tirar release/*" })).toBeNull())
  expect(field).toHaveFocus()
  // E o próximo aviso, cancelado, volta ao botão que o abriu.
  await waitFor(() => expect(screen.getByLabelText("Docker")).toBeEnabled())
  await userEvent.type(field, "prod{Enter}")
  await waitFor(() => expect(screen.getByRole("button", { name: "Tirar prod" })).toBeEnabled())
  await userEvent.click(screen.getByRole("button", { name: "Tirar prod" }))
  await userEvent.click(await screen.findByRole("button", { name: "Cancelar" }))
  await waitFor(() => expect(screen.getByRole("button", { name: "Tirar prod" })).toHaveFocus())
})

it("o time só fecha mais, e a tela diz o que a escolha guardada não muda", async () => {
  organization.policy.git = { protectDefault: "tasks", protected: ["main"] }
  organization.policy.sandbox = { preview: false }
  team.policy.git = { pushOptions: "off" }
  open(admin)
  await choose("Regras de", "Web")
  await userEvent.click(await screen.findByLabelText(BRANCH))
  expect((await screen.findAllByRole("option")).map((o) => o.textContent)).toEqual([
    "Da organização (só nas tarefas)",
    "Em todas as sandboxes",
  ])
  await userEvent.click(screen.getByRole("option", { name: "Em todas as sandboxes" }))
  await waitFor(() =>
    expect(api.updateTeam).toHaveBeenCalledWith("team-web", {
      name: "Web",
      revision: "t1",
      policy: { maintainersEdit: true, git: { pushOptions: "off", protectDefault: "all" } },
    })
  )
  expect(await screen.findByText("Definido pelo time")).toBeTruthy()
  expect(screen.getByText("A escolha guardada, “desligado”, não tem efeito hoje.")).toBeTruthy()
  // O da organização, só ela tira; e o que ela proibiu, o time não escolhe.
  expect(screen.getByText("da organização")).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Tirar main" })).toBeNull()
  expect(screen.queryByLabelText("Preview")).toBeNull()
  expect(row("Preview").getByText("Proibido")).toBeTruthy()
})

it("quem não administra só lê as regras dos times dele", async () => {
  team.can = []
  open({ teams: [TEAM_WEB] })
  expect(await screen.findByText(BRANCH)).toBeTruthy()
  expect(screen.getAllByRole("combobox")).toHaveLength(1)
  expect(screen.queryByRole("button", { name: "Proteger" })).toBeNull()
  expect(screen.queryByRole("button", { name: "Mudar em Times" })).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "O que não se desliga" }))
  expect(await screen.findByText("Docker só dentro da microVM")).toBeTruthy()
})

it("quem não está em time nenhum lê as regras da organização, e nada mais", async () => {
  organization.policy = { maintainersEdit: true, sandbox: { docker: false } }
  api.listTeams.mockResolvedValue([])
  open()
  expect(await screen.findByText(BRANCH)).toBeTruthy()
  expect(screen.getByLabelText("Regras de")).toHaveTextContent("Acme (organização)")
  expect(screen.getByText("Valem para o que é só seu. Num time, valem as regras dele.")).toBeTruthy()
  expect(row("Docker").getByText("Proibido")).toBeTruthy()
  expect(row("Docker").getByText("Definido pela organização")).toBeTruthy()
  // Só leitura: nenhum campo, nem o que é assunto de quem administra.
  expect(screen.getAllByRole("combobox")).toHaveLength(1)
  expect(screen.queryByRole("textbox")).toBeNull()
  expect(screen.queryByText("Mais aberto do que numa instalação nova")).toBeNull()
  expect(screen.queryByRole("button", { name: "Mudar em Times" })).toBeNull()
  expect(api.countDockerSandboxes).not.toHaveBeenCalled()
})

it("num time, conta só as sandboxes dele, e diz quando não conseguiu", async () => {
  organization.policy.sandbox = { docker: false }
  api.countDockerSandboxes.mockImplementation(async (id?: string) => {
    if (!id) throw new Error("fora do ar")
    return 1
  })
  open(admin)
  expect(await screen.findByText("Não foi possível contar as sandboxes com Docker.")).toBeTruthy()
  await choose("Regras de", "Web")
  expect(await screen.findByText("1 sandbox de antes continua com Docker.")).toBeTruthy()
  expect(api.countDockerSandboxes).toHaveBeenLastCalledWith("team-web")
})

it("mostra o que se muda em outra tela, e leva até lá", async () => {
  organization.policy = {
    maintainersEdit: true,
    noWebhooks: true,
    teamAccounts: true,
    teamAccountsAnyRepo: true,
    boardMovers: true,
    personalTokensOff: true,
    sharing: { outsideTeam: true, maxSeconds: 3600 },
  }
  const onOpen = open(admin)
  expect(await screen.findByText("Permitidas, em qualquer repositório")).toBeTruthy()
  expect(screen.getByText("Com qualquer pessoa, por até 1 hora. Quem é convidado pode sugerir.")).toBeTruthy()
  const movers = row("Quem move cartões no quadro comanda o agente")
  expect(movers.getByText("Permitido")).toBeTruthy()
  expect(movers.getByText("Definido pela organização")).toBeTruthy()
  expect(row("Token pessoal nas contas de código").getByText("Proibido")).toBeTruthy()
  expect(row("Webhooks levam o que é do time").getByText("Proibido")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Mudar em Times" }))
  expect(onOpen).toHaveBeenLastCalledWith("teams")
  await userEvent.click(screen.getByRole("button", { name: "Rede" }))
  expect(onOpen).toHaveBeenLastCalledWith("network")
})

it("diz quando não conseguiu ler as regras, e tenta de novo", async () => {
  api.getPolicy.mockRejectedValueOnce(new Error("fora do ar"))
  open(admin)
  expect(await screen.findByText(/Não foi possível carregar as regras: fora do ar/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  expect(await screen.findByLabelText(BRANCH)).toBeTruthy()
})

it("impedir imagens fecha na hora, e afrouxar pede confirmação com o risco", async () => {
  open(admin)
  await choose("Impedir versões com falhas", "Médias ou mais graves")
  await waitFor(() => expect(organization.policy.blueprints).toEqual({ blockFrom: "medium" }))
  await waitFor(() => expect(screen.getByLabelText("Impedir versões com falhas")).toBeEnabled())
  await choose("Impedir versões com falhas", "Só avisar")
  expect(await screen.findByText(/até as críticas, valerão com um aviso/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  await choose("Impedir versões com falhas", "Padrão (críticas)")
  expect(await screen.findByText(/Só as falhas da faixa “críticas”/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Deixar mais aberta" }))
  await waitFor(() => expect(organization.policy.blueprints).toEqual({ blockFrom: undefined }))

  await waitFor(() => expect(screen.getByLabelText("Imagens não verificadas")).toBeEnabled())
  await choose("Imagens não verificadas", "Impedir")
  await waitFor(() => expect(organization.policy.blueprints).toEqual({ unverified: true }))
  await waitFor(() => expect(screen.getByLabelText("Imagens não verificadas")).toBeEnabled())
  await choose("Imagens não verificadas", "Padrão (só avisar)")
  expect(await screen.findByText(/sem que se saiba que falhas têm/)).toBeTruthy()
})

it("deixar de perguntar pela conta do login avisa o risco, e o time só liga", async () => {
  open(admin)
  await choose("Conta do login dos agentes", "Não conferir")
  expect(await screen.findByText(/pode trocar o login da pessoa pelo de outra conta/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Deixar mais aberta" }))
  await waitFor(() => expect(organization.policy.sandbox).toEqual({ confirmLogin: false }))

  await waitFor(() => expect(screen.getByLabelText("Regras de")).toBeEnabled())
  await choose("Regras de", "Web")
  await userEvent.click(await screen.findByLabelText("Conta do login dos agentes"))
  expect((await screen.findAllByRole("option")).map((o) => o.textContent)).toEqual([
    expect.stringMatching(/não conferir/),
    "Perguntar",
  ])
})

it("nas imagens, o time só vê o que impede mais", async () => {
  organization.policy.blueprints = { blockFrom: "high", unfixed: true }
  open(admin)
  await choose("Regras de", "Web")
  await userEvent.click(await screen.findByLabelText("Impedir versões com falhas"))
  expect((await screen.findAllByRole("option")).map((o) => o.textContent)).toEqual([
    "Da organização (altas ou críticas)",
    "Médias ou mais graves",
  ])
  await userEvent.click(screen.getByRole("option", { name: "Médias ou mais graves" }))
  await waitFor(() => expect(team.policy.blueprints).toEqual({ blockFrom: "medium" }))
  // Ligada pela organização, não há o que escolher.
  expect(screen.queryByLabelText("Contar falhas sem correção")).toBeNull()
})

it("no revisor, aumentar um limite pede confirmação e diminuir não", async () => {
  organization.policy.review = { maxDiffKB: 300 }
  open(admin)
  expect(await screen.findByLabelText("Maior mudança revisada")).toHaveTextContent("300 KB")
  await choose("Tempo de cada revisão", "10 minutos")
  await waitFor(() => expect(organization.policy.review).toEqual({ maxDiffKB: 300, maxMinutes: 10 }))
  await waitFor(() => expect(screen.getByLabelText("Maior mudança revisada")).toBeEnabled())
  await choose("Maior mudança revisada", "1 MB")
  expect(await screen.findByText(/Mudanças maiores serão lidas/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }))
  await choose("Login do agente em forks", "Permitido")
  expect(await screen.findByText(/pode fazer o agente copiá-los, disfarçados/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Deixar mais aberta" }))
  expect(await screen.findByText(/O login do agente vai à revisão/)).toBeTruthy()
})

it("no revisor, o time só desliga e diminui", async () => {
  open({ teams: [TEAM_WEB] })
  await screen.findByText("Revisor de código")
  expect(screen.queryByLabelText("Login do agente em forks")).toBeNull()
  await userEvent.click(screen.getByLabelText("Comentários por revisão"))
  expect((await screen.findAllByRole("option")).map((o) => o.textContent)).toEqual([
    "Da organização (20 comentários)",
    "5 comentários",
    "10 comentários",
  ])
  await userEvent.click(screen.getByRole("option", { name: "5 comentários" }))
  await waitFor(() => expect(team.policy.review).toEqual({ maxComments: 5 }))
  await waitFor(() => expect(screen.getByLabelText("Revisor de código")).toBeEnabled())
  await choose("Revisor de código", "Proibido")
  await waitFor(() => expect(team.policy.review).toEqual({ maxComments: 5, enabled: false }))
})

it("na correção do CI, abrir pede confirmação, e o time só restringe", async () => {
  open(admin)
  await choose("Tentativas por MR ou PR", "1 tentativa")
  await waitFor(() => expect(organization.policy.fix).toEqual({ maxAttempts: 1 }))
  await waitFor(() => expect(screen.getByLabelText("Trecho do log do CI")).toBeEnabled())
  await choose("Mudar o pipeline ao corrigir", "Permitido")
  expect(await screen.findByText(/Um CI verde pode ser só uma verificação a menos/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Deixar mais aberta" }))
  expect(await screen.findByText(/o agente pode mudar os arquivos do pipeline, e com eles/)).toBeTruthy()
})

it("na correção do CI, o time desliga e diminui", async () => {
  open({ teams: [TEAM_WEB] })
  await screen.findByText("Correção do CI", { selector: "h3" })
  expect(screen.queryByLabelText("Mudar o pipeline ao corrigir")).toBeNull()
  await choose("Trecho do log do CI", "8 KB")
  await waitFor(() => expect(team.policy.fix).toEqual({ logKB: 8 }))
})

it("nas tarefas divididas, aumentar pede confirmação, e o time só diminui", async () => {
  open(admin)
  await choose("Partes por tarefa", "2 partes")
  await waitFor(() => expect(organization.policy.split).toEqual({ maxParts: 2 }))
  await waitFor(() => expect(screen.getByLabelText("Partes ao mesmo tempo")).toBeEnabled())
  await choose("Partes ao mesmo tempo", "6 partes")
  expect(await screen.findByText(/sobram menos para as outras/)).toBeTruthy()
})

it("nas tarefas divididas, o time desliga", async () => {
  open({ teams: [TEAM_WEB] })
  await choose("Tarefas divididas", "Proibido")
  await waitFor(() => expect(team.policy.split).toEqual({ enabled: false }))
})

it("a organização escolhe os prazos do login, e só o que os aumenta avisa do risco", async () => {
  open(admin)
  await choose("Validade do login", "8 horas")
  await waitFor(() =>
    expect(api.setOrganization).toHaveBeenLastCalledWith(
      expect.objectContaining({ policy: { maintainersEdit: false, login: { maxSeconds: 28_800 } } })
    )
  )
  await choose("Tempo sem uso", "Até 30 minutos")
  await waitFor(() =>
    expect(api.setOrganization).toHaveBeenLastCalledWith(
      expect.objectContaining({
        policy: { maintainersEdit: false, login: { maxSeconds: 28_800, idleSeconds: 1800 } },
      })
    )
  )
  // Voltar a "sem limite" aumenta, embora o número diminua.
  await choose("Tempo sem uso", "Padrão (sem limite)")
  expect(await screen.findByText(/Um navegador que ninguém está usando/)).toBeTruthy()
})

it("a organização exige o segundo fator, e só deixar de exigir avisa do risco", async () => {
  const label = "Segundo fator de quem entra com senha"
  open(admin)
  await choose(label, "Obrigatório para todos")
  await waitFor(() =>
    expect(api.setOrganization).toHaveBeenLastCalledWith(
      expect.objectContaining({ policy: { maintainersEdit: false, login: { secondFactor: "everyone" } } })
    )
  )
  await choose(label, "Obrigatório para administradores")
  expect(await screen.findByText(/Quem não administra poderá entrar só com ela/)).toBeTruthy()
})

it("diz que um login longo não mantém os tokens de API valendo", async () => {
  open(admin)
  await screen.findByLabelText("Validade do login")
  const stop = /Os tokens de API de quem usa um provedor param 30 dias depois da última entrada/
  expect(screen.queryByText(stop)).toBeNull()
  await choose("Validade do login", "30 dias")
  const risk = await screen.findByRole("alertdialog")
  expect(within(risk).getByText(/perder o papel no provedor de login/).textContent).toMatch(/podem parar com a pessoa/)
  await userEvent.click(within(risk).getAllByRole("button").at(-1)!)
  expect(await screen.findByText(stop)).toBeTruthy()
})

it("com os tokens desligados, o login recente ainda vale para o chat", async () => {
  api.getApiTokenPolicy.mockResolvedValue({ enabled: false, maxDays: 90, loginDays: 7 })
  api.listChatAccounts.mockResolvedValue({ items: [{ service: "slack", name: "Slack", linked: false }], content: true })
  open(admin)
  await screen.findByLabelText("Validade do login")
  await choose("Validade do login", "30 dias")
  await userEvent.click(
    within(await screen.findByRole("alertdialog"))
      .getAllByRole("button")
      .at(-1)!
  )
  expect(await screen.findByText(/^A conversa pelo chat de quem usa um provedor para 7 dias depois/)).toBeTruthy()
})

it("os prazos do login não são regra de time", async () => {
  open({ teams: [{ ...TEAM_WEB, can: ["team:edit", "team:view"] }] })
  await screen.findByLabelText(BRANCH)
  expect(screen.queryByText("Validade do login")).toBeNull()
})
