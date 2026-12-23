import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Agent } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { rowAction } from "@/test/row-menu"
import { AgentsSection, settingsWith } from "./agents-section"

const { api, toast } = vi.hoisted(() => ({
  api: { listAgents: vi.fn(), setAgents: vi.fn(), createAgent: vi.fn(), updateAgent: vi.fn(), deleteAgent: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const claude = {
  args: ["claude"],
  prompt: "argument" as const,
  env: [] as string[],
  custom: false,
  id: "claude",
  name: "Claude Code",
  command: "claude",
  hosts: [".anthropic.com"],
  enabled: true,
  mcpServers: true,
  default: true,
}
const opencode = {
  args: ["opencode"],
  prompt: "option" as const,
  env: [] as string[],
  custom: false,
  id: "opencode",
  name: "OpenCode",
  command: "opencode",
  hosts: ["opencode.ai"],
  enabled: true,
  mcpServers: true,
  default: false,
}
const codex = {
  args: ["codex"],
  prompt: "argument" as const,
  env: [] as string[],
  custom: false,
  id: "codex",
  name: "Codex",
  command: "codex",
  hosts: ["api.openai.com"],
  enabled: false,
  mcpServers: true,
  default: false,
}

const acme = {
  id: "acme",
  name: "Acme",
  args: ["acme", "launch", "dev time"],
  command: "acme launch 'dev time'",
  base: "claude",
  prompt: "option",
  promptFlag: "--msg",
  hosts: ["llm.acme.com"],
  env: ["ACME_TOKEN"],
  install: "RUN true",
  custom: true,
  enabled: false,
  mcpServers: true,
  default: false,
}

beforeEach(() => {
  vi.clearAllMocks()
  api.listAgents.mockResolvedValue([claude, opencode, codex])
  api.setAgents.mockResolvedValue(undefined)
  api.createAgent.mockImplementation(async (a) => ({ ...a, custom: true }))
  api.updateAgent.mockImplementation(async (_id, a) => ({ ...a, custom: true }))
  api.deleteAgent.mockResolvedValue(undefined)
})

it("monta a configuração com uma mudança", () => {
  const agents = [claude, opencode, codex]
  expect(settingsWith(agents, { enable: "codex" })).toEqual({
    enabled: ["claude", "opencode", "codex"],
    default: "claude",
  })
  expect(settingsWith(agents, { disable: "opencode" })).toEqual({ enabled: ["claude"], default: "claude" })
  expect(settingsWith(agents, { default: "opencode" })).toEqual({
    enabled: ["claude", "opencode"],
    default: "opencode",
  })
  expect(settingsWith([{ ...claude, default: false }], {})).toEqual({ enabled: ["claude"], default: "claude" })
})

it("a entrada de login acompanha o agente e não aparece na lista", async () => {
  const login = { ...acme, id: "acme-login", name: "Acme: entrar", loginOf: "acme", enabled: true }
  const agents = [claude, { ...acme, enabled: true }, login]
  expect(settingsWith(agents as Agent[], { disable: "claude" }).enabled).toEqual(["acme"])
  api.listAgents.mockResolvedValue(agents)
  renderWithQuery(<AgentsSection />)
  await screen.findByText("Acme")
  expect(screen.queryByText("Acme: entrar")).toBeNull()
})

it("homologa, desliga e troca o padrão", async () => {
  renderWithQuery(<AgentsSection />)
  const row = (name: string) => screen.getByText(name).closest("li")!
  await screen.findByText("OpenCode")
  expect(within(row("Claude Code")).getByText("padrão")).toBeTruthy()
  expect(within(row("Claude Code")).getByRole("switch").getAttribute("aria-disabled")).toBe("true")
  expect(within(row("Codex")).queryByRole("button", { name: "Tornar padrão" })).toBeNull()

  await userEvent.click(within(row("Codex")).getByRole("switch", { name: "Homologar Codex" }))
  await waitFor(() =>
    expect(api.setAgents).toHaveBeenLastCalledWith({ enabled: ["claude", "opencode", "codex"], default: "claude" })
  )
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Agentes salvos"))
  await userEvent.click(within(row("OpenCode")).getByRole("button", { name: "Tornar padrão" }))
  await waitFor(() =>
    expect(api.setAgents).toHaveBeenLastCalledWith({ enabled: ["claude", "opencode"], default: "opencode" })
  )
})

it("diz por que um agente fica fora das sandboxes novas", async () => {
  const blocked = "A imagem do agente acme foi impedida: 1 falha crítica (CVE-2099-0002 em lodash)."
  api.listAgents.mockResolvedValue([claude, { ...acme, enabled: true, blocked }])
  renderWithQuery(<AgentsSection />)
  const row = within((await screen.findByText("Acme")).closest("li")!)
  expect(row.getByText("impedido")).toBeTruthy()
  expect(row.getByText(`Fora das sandboxes novas. ${blocked}`)).toBeTruthy()
})

it("avisa quando não salva e quando não carrega", async () => {
  api.setAgents.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<AgentsSection />)
  await userEvent.click(await screen.findByRole("switch", { name: "Homologar OpenCode" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())

  api.listAgents.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<AgentsSection />)
  expect(await screen.findByText(/os agentes/)).toBeTruthy()
})

it("cadastra um launcher", async () => {
  renderWithQuery(<AgentsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Cadastrar agente" }))
  const save = screen.getByRole("button", { name: "Cadastrar agente" })
  expect(save.hasAttribute("disabled")).toBe(true)
  await userEvent.type(screen.getByLabelText("Nome"), "Acme Launcher")
  expect((screen.getByLabelText("Identificador") as HTMLInputElement).value).toBe("acme-launcher")
  await userEvent.type(screen.getByLabelText("Comando"), `acme launch "dev`)
  expect(screen.getByText("Feche as aspas.")).toBeTruthy()
  await userEvent.type(screen.getByLabelText("Comando"), ` time"`)
  await userEvent.click(screen.getByLabelText("Baseado em"))
  await userEvent.click(await screen.findByRole("option", { name: "Claude Code" }))
  await userEvent.click(screen.getByLabelText("Primeira mensagem"))
  await userEvent.click(await screen.findByRole("option", { name: "Por uma opção" }))
  await userEvent.clear(screen.getByLabelText("Opção da mensagem"))
  await userEvent.type(screen.getByLabelText("Opção da mensagem"), "--msg")
  await userEvent.type(screen.getByLabelText("Destinos da internet"), "llm.acme.com{Enter}*.acme.com")
  await userEvent.type(screen.getByLabelText("Variáveis de que ele precisa"), "ACME_TOKEN")
  await userEvent.type(screen.getByLabelText("Destinos só da instalação"), "downloads.acme.com")
  await userEvent.type(screen.getByLabelText("Comando de login"), "outro login")
  expect(screen.getByText("O login usa o mesmo executável do agente (acme).")).toBeTruthy()
  expect(save.hasAttribute("disabled")).toBe(true)
  await userEvent.clear(screen.getByLabelText("Comando de login"))
  await userEvent.type(screen.getByLabelText("Comando de login"), "acme login --remote")
  expect(screen.getByText(/"Acme Launcher: entrar"/)).toBeTruthy()
  await userEvent.type(screen.getByLabelText("Variável da pasta de estado"), "acme_home")
  await userEvent.click(save)
  await waitFor(() =>
    expect(api.createAgent).toHaveBeenCalledWith({
      id: "acme-launcher",
      name: "Acme Launcher",
      args: ["acme", "launch", "dev time"],
      base: "claude",
      prompt: "option",
      promptFlag: "--msg",
      hosts: ["llm.acme.com", "*.acme.com"],
      env: ["ACME_TOKEN"],
      install: "",
      installHosts: ["downloads.acme.com"],
      login: ["acme", "login", "--remote"],
      stateEnv: "ACME_HOME",
    })
  )
  expect(toast.success).toHaveBeenCalledWith("Agente cadastrado", expect.anything())
  expect(await screen.findByRole("button", { name: "Cadastrar agente" })).toBeTruthy()
})

it("edita, apaga e volta sem salvar", async () => {
  api.listAgents.mockResolvedValue([claude, acme])
  renderWithQuery(<AgentsSection />)
  const row = (await screen.findByText("Acme")).closest("li")!
  expect(within(row).getByText("cadastrado")).toBeTruthy()
  expect(within(row).getByText(/precisa de ACME_TOKEN/)).toBeTruthy()
  expect(within(screen.getByText("Claude Code").closest("li")!).queryByRole("button", { name: /Editar/ })).toBeNull()

  await userEvent.click(within(row).getByRole("button", { name: "Editar Acme" }))
  expect((screen.getByLabelText("Comando") as HTMLInputElement).value).toBe(`acme launch "dev time"`)
  expect(screen.queryByLabelText("Identificador")).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Agentes homologados" }))
  await userEvent.click(await screen.findByRole("button", { name: "Editar Acme" }))
  await userEvent.click(screen.getByLabelText("Primeira mensagem"))
  await userEvent.click(await screen.findByRole("option", { name: "Não envia" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.updateAgent).toHaveBeenCalledWith(
      "acme",
      expect.objectContaining({ prompt: "none", promptFlag: "", base: "claude" })
    )
  )

  await rowAction("Acme", "Apagar")
  await userEvent.click(await screen.findByRole("button", { name: "Apagar" }))
  await waitFor(() => expect(api.deleteAgent).toHaveBeenCalledWith("acme"))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Agente apagado"))
})

it("avisa quando não cadastra nem apaga", async () => {
  api.listAgents.mockResolvedValue([claude, acme])
  api.updateAgent.mockRejectedValue(new Error("fora do ar"))
  api.deleteAgent.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<AgentsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar Acme" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(1))
  await userEvent.click(screen.getByRole("button", { name: "Agentes homologados" }))
  await rowAction("Acme", "Apagar")
  await userEvent.click(await screen.findByRole("button", { name: "Apagar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(2))
})

it("acompanha a instalação do agente", async () => {
  const installing = { ...acme, build: "building" }
  api.listAgents.mockResolvedValueOnce([claude, installing]).mockResolvedValue([claude, { ...acme, build: "ready" }])
  renderWithQuery(<AgentsSection />)
  const row = (await screen.findByText("Acme")).closest("li")!
  expect(within(row).getByText("instalando")).toBeTruthy()
  const toggle = within(row).getByRole("switch", { name: "Homologar Acme" })
  expect(toggle.getAttribute("aria-disabled")).toBe("true")
  expect(toggle.getAttribute("title")).toBe("Homologue quando a instalação terminar")

  await userEvent.click(within(row).getByRole("button", { name: "Editar Acme" }))
  expect(screen.getByText(/^Instalando/)).toBeTruthy()
  expect(screen.getByRole("button", { name: "Salvar" }).hasAttribute("disabled")).toBe(true)
  // A lista volta a consultar até a instalação terminar.
  await waitFor(() => expect(screen.getByText(/^Instalado/)).toBeTruthy(), { timeout: 7_000 })
}, 10_000)

it("mostra o log da instalação que falhou", async () => {
  api.listAgents.mockResolvedValue([claude, { ...acme, build: "failed", buildLog: "npm ERR! 404 @acme/cli" }])
  api.updateAgent.mockImplementation(async (_id, a) => ({ ...a, custom: true, build: "building" }))
  renderWithQuery(<AgentsSection />)
  const row = (await screen.findByText("Acme")).closest("li")!
  expect(within(row).getByText("instalação falhou")).toBeTruthy()
  await userEvent.click(within(row).getByRole("button", { name: "Editar Acme" }))
  expect(screen.getByText(/última instalação falhou/)).toBeTruthy()
  expect(screen.getByText("npm ERR! 404 @acme/cli")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(toast.success).toHaveBeenCalledWith("Agente salvo", {
      description: "A instalação começou; a lista mostra quando terminar.",
    })
  )
})

it("duplica um cadastrado e volta com o foco no menu dele", async () => {
  api.listAgents.mockResolvedValue([claude, { ...acme, enabled: true }])
  renderWithQuery(<AgentsSection />)
  await rowAction("Acme", "Duplicar")
  expect(screen.getByRole("heading", { name: "Duplicar Acme" })).toBeInTheDocument()
  const name = screen.getByLabelText("Nome")
  expect(name).toHaveFocus()
  expect(name).toHaveValue("Acme (cópia)")
  expect(screen.getByLabelText("Identificador")).toHaveValue("acme-copia")
  await userEvent.keyboard("{Escape}")
  expect(await screen.findByRole("button", { name: "Mais ações de Acme" })).toHaveFocus()
  expect(api.createAgent).not.toHaveBeenCalled()

  await rowAction("Acme", "Duplicar")
  await userEvent.keyboard("Acme homologação")
  await userEvent.clear(screen.getByLabelText("Instalação"))
  await userEvent.type(screen.getByLabelText("Instalação"), "RUN false")
  await userEvent.click(screen.getByRole("button", { name: "Cadastrar agente" }))
  await waitFor(() =>
    expect(api.createAgent).toHaveBeenCalledWith(
      expect.objectContaining({ id: "acme-homologacao", args: acme.args, install: "RUN false", hosts: acme.hosts })
    )
  )
  // Cadastrar não homologa.
  expect(api.setAgents).not.toHaveBeenCalled()
})

it("o agente da plataforma também se duplica, como base da cópia", async () => {
  renderWithQuery(<AgentsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Duplicar OpenCode" }))
  await userEvent.click(screen.getByRole("button", { name: "Cadastrar agente" }))
  await waitFor(() =>
    expect(api.createAgent).toHaveBeenCalledWith(expect.objectContaining({ id: "opencode-copia", base: "opencode" }))
  )
})
