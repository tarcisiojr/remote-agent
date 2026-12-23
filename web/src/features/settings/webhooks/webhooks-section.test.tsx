import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Webhook, WebhookDelivery } from "@/lib/api"
import { ADMIN_CAN, renderWithQuery, TEAM_WEB } from "@/test/render"
import { WebhooksSection } from "./webhooks-section"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getWebhookPolicy: vi.fn(),
    setWebhookPolicy: vi.fn(),
    listWebhooks: vi.fn(),
    createWebhook: vi.fn(),
    updateWebhook: vi.fn(),
    deleteWebhook: vi.fn(),
    rotateWebhookSecret: vi.fn(),
    pingWebhook: vi.fn(),
    listWebhookDeliveries: vi.fn(),
    resendWebhookDelivery: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const ADMIN = { can: ADMIN_CAN }
const hook = (w: Partial<Webhook> = {}): Webhook => ({
  id: "whk-1",
  name: "CI",
  scope: "personal",
  ownerId: "ana",
  owner: "Ana",
  url: "https://ci.example.com/chave",
  host: "ci.example.com",
  events: ["task.failed"],
  state: "active",
  createdAt: "2026-12-01T00:00:00Z",
  can: ["webhook:delete", "webhook:edit", "webhook:view"],
  ...w,
})
const delivery = (d: Partial<WebhookDelivery> = {}): WebhookDelivery => ({
  id: "whd-1",
  eventId: "evt-1",
  type: "task.failed",
  status: "failed",
  manual: false,
  attempts: 1,
  error: "rejected",
  statusCode: 500,
  body: '{"id":"evt-1"}',
  createdAt: new Date().toISOString(),
  ...d,
})

beforeEach(() => {
  vi.clearAllMocks()
  api.getWebhookPolicy.mockResolvedValue({ enabled: true, hosts: [] })
  api.listWebhooks.mockResolvedValue([])
  api.listWebhookDeliveries.mockResolvedValue({ items: [], nextCursor: null })
  for (const name of [
    "setWebhookPolicy",
    "updateWebhook",
    "deleteWebhook",
    "pingWebhook",
    "resendWebhookDelivery",
  ] as const) {
    api[name].mockResolvedValue(undefined)
  }
})

const click = async (name: string | RegExp) => userEvent.click(await screen.findByRole("button", { name }))
const open = (name = /^CI/) => click(name)

it("cria um webhook e mostra o segredo uma vez", async () => {
  api.createWebhook.mockResolvedValue({ ...hook(), secret: "whsec_c2VncmVkbw" })
  const cared = { ...TEAM_WEB, can: ["team:webhooks"] }
  renderWithQuery(<WebhooksSection />, { teams: [cared] })
  expect(await screen.findByText(/Nenhum webhook/)).toBeTruthy()
  await click("Novo webhook")
  await userEvent.type(screen.getByLabelText("Nome"), " CI ")
  await userEvent.type(screen.getByLabelText("Endereço"), "https://ci.example.com/chave")
  const submit = screen.getByRole("button", { name: "Criar webhook" }) as HTMLButtonElement
  expect(submit.disabled).toBe(true)
  await userEvent.click(screen.getByRole("checkbox", { name: "Uma tarefa falhou" }))
  await userEvent.click(screen.getByRole("checkbox", { name: "Uma tarefa começou" }))
  await userEvent.click(screen.getByRole("checkbox", { name: "Uma tarefa começou" }))
  await userEvent.click(screen.getByRole("combobox", { name: "De quem são os eventos" }))
  await userEvent.click(await screen.findByRole("option", { name: "Time Web" }))
  expect(screen.getByText(/mesmo das que você não vê na tela.*sem títulos nem nomes de sessão/)).toBeTruthy()
  await userEvent.click(submit)
  await waitFor(() =>
    expect(api.createWebhook).toHaveBeenCalledWith({
      name: "CI",
      url: "https://ci.example.com/chave",
      events: ["task.failed"],
      scope: "team",
      teamId: "team-web",
    })
  )
  expect(await screen.findByText("whsec_c2VncmVkbw")).toBeTruthy()
  expect(document.activeElement?.textContent).toContain("Webhook CI criado")
  await click("Já copiei")
  expect(screen.queryByText("whsec_c2VncmVkbw")).toBeNull()
})

it("mantém o formulário quando a criação falha, e deixa desistir", async () => {
  api.getWebhookPolicy.mockResolvedValue({ enabled: true, hosts: [".example.com"] })
  api.createWebhook.mockRejectedValue(new Error("destino fora da lista"))
  renderWithQuery(<WebhooksSection />)
  await click("Novo webhook")
  expect(screen.getByText(".example.com")).toBeTruthy()
  expect(screen.queryByLabelText("De quem são os eventos")).toBeNull()
  await userEvent.type(screen.getByLabelText("Nome"), "CI")
  await userEvent.type(screen.getByLabelText("Endereço"), "https://ci.example.org/x")
  await userEvent.click(screen.getByRole("checkbox", { name: "Um MR ou PR foi aberto" }))
  await click("Criar webhook")
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível criar o webhook", {
      description: "destino fora da lista",
    })
  )
  await click("Cancelar")
  expect(screen.queryByRole("form", { name: "Novo webhook" })).toBeNull()
})

it("envia um teste, pausa, troca o segredo e apaga", async () => {
  api.listWebhooks.mockResolvedValue([hook({ lastDeliveredAt: "2026-12-01T00:00:00Z" })])
  api.rotateWebhookSecret.mockResolvedValue({ secret: "whsec_bm92bw" })
  renderWithQuery(<WebhooksSection />)
  expect(await screen.findByText("entregando")).toBeTruthy()
  expect(screen.queryByText("https://ci.example.com/chave")).toBeNull()
  await open()
  expect(screen.getByText("https://ci.example.com/chave")).toBeTruthy()
  expect(await screen.findByText(/Nada enviado/)).toBeTruthy()
  await click("Enviar teste")
  await waitFor(() => expect(api.pingWebhook).toHaveBeenCalledWith("whk-1"))
  expect(toast.success).toHaveBeenCalledWith("Teste a caminho", expect.anything())
  await click("Pausar")
  await waitFor(() => expect(api.updateWebhook).toHaveBeenCalledWith("whk-1", { state: "paused" }))
  await click("Trocar o segredo de CI")
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Trocar segredo" }))
  expect(await screen.findByText("whsec_bm92bw")).toBeTruthy()
  expect(screen.getByText(/O antigo continua valendo por 24 horas/)).toBeTruthy()
  await click("Apagar CI")
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Apagar" }))
  await waitFor(() => expect(api.deleteWebhook).toHaveBeenCalledWith("whk-1"))
})

it("edita sem mudar de quem são os eventos", async () => {
  api.listWebhooks.mockResolvedValue([hook()])
  renderWithQuery(<WebhooksSection />, ADMIN)
  await open()
  await click("Editar")
  await click("Cancelar")
  await click("Editar")
  expect(screen.queryByLabelText("De quem são os eventos")).toBeNull()
  await userEvent.type(screen.getByLabelText("Nome"), " novo")
  await click("Salvar")
  await waitFor(() =>
    expect(api.updateWebhook).toHaveBeenCalledWith("whk-1", {
      name: "CI novo",
      url: "https://ci.example.com/chave",
      events: ["task.failed"],
    })
  )
  expect(await screen.findByRole("button", { name: "Editar" })).toBeTruthy()
})

it("explica um webhook desligado por falhas e o liga de novo", async () => {
  api.listWebhooks.mockResolvedValue([hook({ state: "failed" })])
  renderWithQuery(<WebhooksSection />)
  expect(await screen.findByText("desligado por falhas")).toBeTruthy()
  await open()
  expect(screen.getByText(/Corrija-o e ligue de novo/)).toBeTruthy()
  expect((screen.getByRole("button", { name: "Enviar teste" }) as HTMLButtonElement).disabled).toBe(true)
  await click("Ligar")
  await waitFor(() => expect(api.updateWebhook).toHaveBeenCalledWith("whk-1", { state: "active" }))
})

it("mostra o histórico com o corpo, e reenvia", async () => {
  api.listWebhooks.mockResolvedValue([hook()])
  api.listWebhookDeliveries.mockResolvedValue({
    items: [
      delivery(),
      delivery({
        id: "whd-2",
        type: "ping",
        status: "pending",
        attempts: 2,
        nextAttemptAt: "2026-12-22T00:00:00Z",
        body: undefined,
      }),
      delivery({ id: "whd-3", type: "task.started", status: "discarded", attempts: 0, body: undefined }),
    ],
    nextCursor: null,
  })
  renderWithQuery(<WebhooksSection />)
  await open()
  await open(/^falhou/)
  expect(screen.getByLabelText("Corpo enviado").textContent).toContain('"id": "evt-1"')
  await open(/^tentando de novo/)
  expect(screen.getByText(/próxima tentativa/)).toBeTruthy()
  await open(/^descartado/)
  expect(screen.getByText(/não foi guardado/)).toBeTruthy()
  await click("Reenviar")
  await waitFor(() => expect(api.resendWebhookDelivery).toHaveBeenCalledWith("whk-1", "whd-1"))
})

it("diz o que falhou em cada ação", async () => {
  const refused = new Error("não deu")
  for (const name of ["pingWebhook", "updateWebhook", "rotateWebhookSecret", "resendWebhookDelivery"] as const) {
    api[name].mockRejectedValue(refused)
  }
  api.listWebhooks.mockResolvedValue([hook()])
  api.listWebhookDeliveries.mockResolvedValue({ items: [delivery()], nextCursor: null })
  renderWithQuery(<WebhooksSection />)
  await open()
  await open(/^falhou/)
  await click("Reenviar")
  await click("Enviar teste")
  await click("Pausar")
  await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(3))
  expect(toast.error).toHaveBeenCalledWith("Não foi possível pausar", { description: "não deu" })
})

it("deixa quem administra apagar o de outra pessoa, sem ver o endereço nem o histórico", async () => {
  api.listWebhooks.mockResolvedValue([
    hook({ ownerId: "bia", owner: "Bia", url: undefined, can: ["webhook:delete", "webhook:view"] }),
  ])
  renderWithQuery(<WebhooksSection />, ADMIN)
  expect(await screen.findByText(/de Bia/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: /^CI/ })).toBeNull()
  await click("Apagar CI")
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Apagar" }))
  await waitFor(() => expect(api.deleteWebhook).toHaveBeenCalledWith("whk-1"))
})

it("mostra a regra da organização a todos, e só quem administra a muda", async () => {
  api.getWebhookPolicy.mockResolvedValue({ enabled: false, hosts: [] })
  const { unmount } = renderWithQuery(<WebhooksSection />)
  expect(await screen.findByText(/fale com quem administra/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Novo webhook" })).toBeNull()
  expect(screen.queryByRole("switch")).toBeNull()
  unmount()

  api.listWebhooks.mockResolvedValue([hook({ blocked: "policy" })])
  renderWithQuery(<WebhooksSection />, ADMIN)
  expect(await screen.findByText("parado pela organização")).toBeTruthy()
  await userEvent.click(screen.getByRole("switch", { name: "Deixar criar e usar webhooks" }))
  await waitFor(() => expect(api.setWebhookPolicy).toHaveBeenCalledWith({ enabled: true, hosts: [] }))
  expect(screen.queryByRole("button", { name: "Salvar destinos" })).toBeNull()
  await userEvent.type(screen.getByLabelText("Destinos aceitos"), "ci.example.com")
  await click("Salvar destinos")
  await waitFor(() => expect(api.setWebhookPolicy).toHaveBeenCalledWith({ enabled: false, hosts: ["ci.example.com"] }))
})

it("mostra o código da linguagem escolhida", async () => {
  const user = userEvent.setup()
  renderWithQuery(<WebhooksSection />)
  expect((await screen.findByLabelText("receptor.mjs")).textContent).toContain("timingSafeEqual")
  await user.click(screen.getByRole("tab", { name: "Python" }))
  expect(screen.getByLabelText("receptor.py").textContent).toContain("hmac")
  await user.click(screen.getByRole("button", { name: "Copiar" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Copiado", { description: "receptor.py" }))
})

it("oferece nova tentativa quando não carrega", async () => {
  api.listWebhooks.mockRejectedValueOnce(new Error("fora do ar"))
  renderWithQuery(<WebhooksSection />)
  expect(await screen.findByText(/Não foi possível carregar os webhooks: fora do ar/)).toBeTruthy()
  await click("Tentar de novo")
  expect(await screen.findByText(/Nenhum webhook/)).toBeTruthy()
})

it("diz por que um aviso está sem o conteúdo", async () => {
  api.listWebhooks.mockResolvedValue([hook({ blocked: "access" })])
  const lost = { body: undefined, lastAttemptAt: "2026-12-01T00:00:00Z" }
  api.listWebhookDeliveries.mockResolvedValue({
    items: [
      delivery({ ...lost, id: "whd-1", type: "task.completed" }),
      delivery({ ...lost, id: "whd-2", type: "task.started", status: "discarded" }),
      delivery({ body: undefined, id: "whd-3", type: "task.waiting", status: "pending", attempts: 0 }),
    ],
    nextCursor: null,
  })
  renderWithQuery(<WebhooksSection />)
  await open()
  for (const name of [/Uma tarefa terminou/, /Uma tarefa começou/, /Uma tarefa ficou à espera/]) await click(name)
  expect(screen.getByText(/só aparece para quem ainda tem acesso/)).toBeTruthy()
  expect(screen.getByText(/não chegou a sair/)).toBeTruthy()
  expect(screen.getByText("Ainda não saiu.")).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Reenviar" })).toBeNull()
})

it("duplica um webhook, que nasce pausado e com segredo próprio", async () => {
  api.listWebhooks.mockResolvedValue([hook()])
  api.createWebhook.mockResolvedValue({ ...hook({ name: "CI (cópia)", state: "paused" }), secret: "whsec_novo" })
  renderWithQuery(<WebhooksSection />)
  await open()
  await click("Duplicar CI")
  expect(screen.getByLabelText("Nome")).toHaveFocus()
  await userEvent.keyboard("{Escape}")
  // A linha continua aberta, e o foco volta para o botão.
  expect(await screen.findByRole("button", { name: "Duplicar CI" })).toHaveFocus()
  await click("Duplicar CI")
  await click("Criar pausado")
  await waitFor(() =>
    expect(api.createWebhook).toHaveBeenCalledWith({
      name: "CI (cópia)",
      url: "https://ci.example.com/chave",
      events: ["task.failed"],
      scope: "personal",
      state: "paused",
    })
  )
  expect(await screen.findByText(/O webhook está pausado/)).toBeInTheDocument()
  expect(screen.getByRole("alert")).toHaveFocus()
})

it("não duplica com os webhooks desligados pela organização", async () => {
  api.getWebhookPolicy.mockResolvedValue({ enabled: false, hosts: [] })
  api.listWebhooks.mockResolvedValue([hook()])
  renderWithQuery(<WebhooksSection />)
  await open()
  expect(screen.getByRole("button", { name: "Editar" })).toBeInTheDocument()
  expect(screen.queryByRole("button", { name: "Duplicar CI" })).toBeNull()
})

it("oferece a auditoria só no webhook da organização, e a esquece ao trocar", async () => {
  api.createWebhook.mockResolvedValue({ ...hook(), secret: "whsec_x" })
  renderWithQuery(<WebhooksSection />, ADMIN)
  await click("Novo webhook")
  await userEvent.type(screen.getByLabelText("Nome"), "SIEM")
  await userEvent.type(screen.getByLabelText("Endereço"), "https://siem.example.com")
  const pick = async (name: string) => {
    await userEvent.click(screen.getByRole("combobox", { name: "De quem são os eventos" }))
    await userEvent.click(await screen.findByRole("option", { name }))
  }
  const audit = { name: "Uma ação entrou na auditoria" }
  expect(screen.queryByRole("checkbox", audit)).toBeNull()
  await pick("Toda a organização")
  await userEvent.click(screen.getByRole("checkbox", audit))
  expect(screen.getByText(/tenta por 72 horas/)).toBeTruthy()
  await userEvent.click(screen.getByRole("checkbox", { name: "Uma tarefa falhou" }))
  await pick("Meus recursos")
  await click("Criar webhook")
  await waitFor(() =>
    expect(api.createWebhook).toHaveBeenCalledWith(
      expect.objectContaining({ events: ["task.failed"], scope: "personal" })
    )
  )
})

it("mostra na linha do webhook o que faltou da auditoria", async () => {
  const since = new Date(Date.now() - 2 * 86_400_000).toISOString()
  const siem = { scope: "organization" as const, events: ["audit.recorded"], state: "paused" as const }
  api.listWebhooks.mockResolvedValue([hook({ ...siem, auditGap: { since } })])
  renderWithQuery(<WebhooksSection />, ADMIN)
  await open(/sem a auditoria desde/)
  expect(screen.getByText(/recebe um registro com o período que faltou/)).toBeInTheDocument()
  await click("Apagar CI")
  expect(screen.getByText(/ainda saem, com o desta exclusão/)).toBeInTheDocument()
})
