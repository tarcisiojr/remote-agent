import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import type { ComposedSkill, Profile, ProfileItem } from "@/lib/api"
import { ADMIN_CAN, renderWithQuery, TEAM_WEB } from "@/test/render"
import { ProfilesSection } from "./profiles-section"

const { api, toast } = vi.hoisted(() => ({
  api: Object.fromEntries(
    [
      "listTeams",
      "listBlueprints",
      "getProfile",
      "saveInstructions",
      "createSkill",
      "importSkill",
      "getProfileItem",
      "updateSkill",
      "setSkillState",
      "deleteProfileItem",
      "listProfileVersions",
      "restoreProfileItem",
      "dismissSkill",
      "previewProfile",
      "getProfilePolicy",
      "setProfilePolicy",
      "getTeamProfilePolicy",
      "setTeamProfilePolicy",
      "listMcpServers",
      "listMcpLogins",
      "getMcpAuthorization",
      "listAgents",
    ].map((name) => [name, vi.fn()])
  ),
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const POLICY = {
  personalSkills: true,
  commands: false,
  personalPlaybooks: true,
  maxFileKb: 256,
  maxFiles: 50,
  maxSkills: 30,
  maxPlaybooks: 50,
  maxLevelKb: 1024,
  personalMcp: true,
  mcpLogins: true,
  maxMcpServers: 10,
  maxMcpKb: 1024,
  mcpSeconds: 60,
}
const SKILL_MD = "---\nname: deploy\ndescription: Publica\n---\n\nPasso 1 <!-- escondido -->"

const item = (p: Partial<ProfileItem> = {}): ProfileItem => ({
  id: "p1",
  level: "person",
  kind: "skill",
  name: "deploy",
  description: "Publica a aplicação",
  enabled: true,
  required: false,
  commands: false,
  version: 2,
  hash: "abc123",
  size: 2048,
  authorId: "ana",
  authorName: "Ana",
  savedAt: "2026-12-20T12:00:00Z",
  ...p,
})
const instructions = (text: string, p: Partial<ProfileItem> = {}) =>
  item({ id: "i1", kind: "instructions", name: "", files: { "instructions.md": text }, ...p })
const profile = (p: Partial<Profile> = {}): Profile => ({
  level: "person",
  canEdit: true,
  instructions: null,
  skills: [],
  playbooks: [],
  dismissed: [],
  policy: POLICY,
  size: 0,
  ...p,
})
const composed = (p: Partial<ComposedSkill>): ComposedSkill => ({ ...item(), state: "active", ...p })

beforeEach(() => {
  vi.resetAllMocks()
  api.listTeams.mockResolvedValue([])
  api.listBlueprints.mockResolvedValue([{ id: "linux", name: "Linux", can: [] }])
  api.getProfile.mockResolvedValue(profile())
  api.previewProfile.mockResolvedValue({ instructions: [], skills: [], mcpServers: [], context: "texto da plataforma" })
  api.getProfileItem.mockResolvedValue(item({ files: { "SKILL.md": SKILL_MD, "ref/api.md": "rotas" } }))
  api.getProfilePolicy.mockResolvedValue(POLICY)
  api.listMcpServers.mockResolvedValue({ items: [], canEdit: false, canDelete: false, limit: 10, allowed: true })
  api.listAgents.mockResolvedValue([])
  api.listMcpLogins.mockResolvedValue([])
  api.getTeamProfilePolicy.mockResolvedValue({
    personalSkills: true,
    commands: true,
    personalPlaybooks: true,
    personalMcp: true,
    mcpLogins: true,
  })
  for (const fn of ["saveInstructions", "setSkillState", "deleteProfileItem", "dismissSkill", "setProfilePolicy"]) {
    api[fn].mockResolvedValue(undefined)
  }
})
afterEach(() => {
  vi.unstubAllGlobals()
})

/** Segura os quadros: o foco que dependesse de um não chegaria, como na máquina carregada. */
const holdFrames = () => vi.stubGlobal("requestAnimationFrame", () => 0)
const pick = async (label: string, option: string) => {
  await userEvent.click(await screen.findByRole("combobox", { name: label }))
  await userEvent.click(await screen.findByRole("option", { name: option }))
}
const openSkill = async () => userEvent.click(await screen.findByRole("button", { name: /^deploy/ }))

it("ensina com um exemplo e salva as instruções", async () => {
  renderWithQuery(<ProfilesSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Começar por este exemplo" }))
  const box = screen.getByRole("textbox", { name: "Instruções em Markdown" }) as HTMLTextAreaElement
  expect(box.value).toContain("português")
  await userEvent.clear(box)
  await userEvent.click(screen.getByRole("tab", { name: "Pré-visualizar" }))
  expect(screen.getByText("Nada escrito ainda.")).toBeTruthy()
  await userEvent.click(screen.getByRole("tab", { name: "Escrever" }))
  await userEvent.type(screen.getByRole("textbox", { name: "Instruções em Markdown" }), "# Regra <b>x</b>")
  await userEvent.click(screen.getByRole("tab", { name: "Pré-visualizar" }))
  expect(screen.getByText("Regra <b>x</b>")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.saveInstructions).toHaveBeenCalledWith("me", "# Regra <b>x</b>", 0))
  await waitFor(() => expect(screen.queryByRole("form", { name: "Instruções do perfil" })).toBeNull())
})

it("não passa por cima de quem salvou no meio da edição", async () => {
  api.getProfile.mockResolvedValue(profile({ instructions: instructions("um", { version: 1 }) }))
  renderWithQuery(<ProfilesSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Editar" }))
  api.saveInstructions.mockRejectedValue(new Error("alguém salvou outra versão"))
  api.getProfile.mockResolvedValue(profile({ instructions: instructions("dois", { version: 2 }) }))
  await userEvent.type(screen.getByRole("textbox", { name: "Instruções em Markdown" }), " meu")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  expect((await screen.findByRole("alert")).textContent).toContain("Alguém salvou outra versão")
  expect(screen.getByRole("button", { name: "Salvar" })).toHaveProperty("disabled", true)
  await userEvent.click(screen.getByRole("button", { name: "Descartar a minha e ver a nova" }))
  expect(await screen.findByText("dois")).toBeTruthy()
})

it("mostra o histórico, volta uma versão e apaga as instruções", async () => {
  api.getProfile.mockResolvedValue(profile({ instructions: instructions("agora") }))
  api.listProfileVersions.mockResolvedValue([
    item({ version: 2 }),
    item({ version: 1, hash: "velho", authorName: "Bia" }),
  ])
  api.getProfileItem.mockResolvedValue(instructions("antes", { version: 1 }))
  api.restoreProfileItem.mockResolvedValue(item({ version: 3 }))
  renderWithQuery(<ProfilesSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Histórico" }))
  await userEvent.click(await screen.findByRole("button", { name: /versão 1, por Bia/ }))
  expect(await screen.findByText("antes")).toBeTruthy()
  expect(screen.getByText("sha256 velho")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Voltar a esta versão" }))
  await waitFor(() => expect(api.restoreProfileItem).toHaveBeenCalledWith("i1", 1))
  await userEvent.click(screen.getByRole("button", { name: "Apagar as instruções" }))
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Apagar" }))
  await waitFor(() => expect(api.saveInstructions).toHaveBeenCalledWith("me", "", 2))
})

it("avisa quando o histórico ou uma versão não carregam", async () => {
  api.getProfile.mockResolvedValue(profile({ instructions: instructions("agora") }))
  api.listProfileVersions.mockRejectedValueOnce(new Error("caiu")).mockResolvedValue([item({ version: 1 })])
  api.getProfileItem.mockRejectedValue(new Error("sumiu"))
  renderWithQuery(<ProfilesSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Histórico" }))
  expect(await screen.findByText("Não foi possível carregar o histórico: caiu")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  await userEvent.click(await screen.findByRole("button", { name: /versão 1/ }))
  expect(await screen.findByText("Não foi possível carregar a versão: sumiu")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  expect(api.getProfileItem).toHaveBeenCalledTimes(2)
})

it("cria uma skill com mais de um arquivo", async () => {
  api.createSkill.mockResolvedValue(item())
  renderWithQuery(<ProfilesSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Nova skill" }))
  expect(document.activeElement).toBe(screen.getByRole("heading", { name: "Nova skill" }))
  const path = screen.getByLabelText("Outro arquivo (opcional)")
  await userEvent.type(path, ".env{Enter}")
  expect(screen.getByText(/Use um caminho como/)).toBeTruthy()
  await userEvent.clear(path)
  await userEvent.type(path, "ref/a.md{Enter}")
  await userEvent.type(screen.getByRole("textbox", { name: "Conteúdo de ref/a.md" }), "rotas")
  await userEvent.type(path, "b.md")
  await userEvent.click(screen.getByRole("button", { name: "Incluir" }))
  await userEvent.click(screen.getByRole("button", { name: "Tirar este arquivo" }))
  expect(screen.queryByRole("button", { name: "b.md" })).toBeNull()
  holdFrames()
  await userEvent.click(screen.getByRole("button", { name: "Salvar skill" }))
  await waitFor(() =>
    expect(api.createSkill).toHaveBeenCalledWith("me", {
      "SKILL.md": expect.stringContaining("name: revisar-migracao"),
      "ref/a.md": "rotas",
    })
  )
  expect(await screen.findByRole("combobox", { name: "Perfil" })).toBe(document.activeElement)
})

it("devolve o foco ao perfil ao sair do editor sem salvar", async () => {
  renderWithQuery(<ProfilesSection />)
  expect(await screen.findByRole("combobox", { name: "Perfil" })).not.toBe(document.activeElement)
  await userEvent.click(await screen.findByRole("button", { name: "Nova skill" }))
  holdFrames()
  await userEvent.click(screen.getByRole("button", { name: "Perfis e skills" }))
  expect(screen.getByRole("combobox", { name: "Perfil" })).toBe(document.activeElement)
  vi.unstubAllGlobals()

  await userEvent.click(screen.getByRole("button", { name: "Nova skill" }))
  await userEvent.type(screen.getByRole("textbox", { name: "Conteúdo de SKILL.md" }), "!")
  await userEvent.click(screen.getByRole("button", { name: "Voltar para Perfis e skills" }))
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Descartar" }))
  expect(await screen.findByRole("combobox", { name: "Perfil" })).toBe(document.activeElement)
})

it("confere a skill importada antes de gravar, como versão nova da que já existe", async () => {
  api.getProfile.mockResolvedValue(profile({ skills: [item()] }))
  api.importSkill.mockRejectedValueOnce(new Error("arquivo grande demais")).mockResolvedValue({ "SKILL.md": SKILL_MD })
  api.updateSkill.mockResolvedValue(item({ version: 3 }))
  renderWithQuery(<ProfilesSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Importar" }))
  const input = screen.getByLabelText("Arquivo da skill")
  await userEvent.upload(input, new File(["x"], "a.zip"))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  await userEvent.upload(input, new File(["x"], "a.zip"))
  expect(await screen.findByRole("heading", { name: "Conferir a skill importada" })).toBeTruthy()
  expect(screen.getByRole("status").textContent).toContain("cria a versão 3")
  expect(api.updateSkill).not.toHaveBeenCalled()
  await userEvent.click(screen.getByRole("button", { name: "Salvar skill" }))
  await waitFor(() => expect(api.updateSkill).toHaveBeenCalledWith("p1", { "SKILL.md": SKILL_MD }, 2))
})

it("lê, edita, liga e exclui uma skill", async () => {
  api.getProfile.mockResolvedValue(profile({ skills: [item()] }))
  renderWithQuery(<ProfilesSection />)
  await openSkill()
  // Texto puro: um comentário HTML que só o agente leria aparece.
  expect(await screen.findByText(/<!-- escondido -->/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "ref/api.md" }))
  expect(screen.getByText("rotas")).toBeTruthy()
  expect(screen.queryByRole("switch", { name: "Obrigatória" })).toBeNull()
  expect(screen.queryByRole("switch", { name: "Usar nos meus agentes" })).toBeNull()
  await userEvent.click(screen.getByRole("switch", { name: "Ligada" }))
  await waitFor(() => expect(api.setSkillState).toHaveBeenCalledWith("p1", { enabled: false, required: false }))
  await userEvent.click(screen.getByRole("button", { name: "Excluir a skill deploy" }))
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Excluir" }))
  await waitFor(() => expect(api.deleteProfileItem).toHaveBeenCalledWith("p1"))

  await userEvent.click(screen.getByRole("button", { name: "Editar" }))
  expect(screen.getByRole("button", { name: "Salvar skill" })).toHaveProperty("disabled", true)
  await userEvent.click(screen.getByRole("button", { name: "Perfis e skills" }))
  await openSkill()
  await userEvent.click(await screen.findByRole("button", { name: "Editar" }))
  await userEvent.type(screen.getByRole("textbox", { name: "Conteúdo de SKILL.md" }), "!")
  api.updateSkill.mockRejectedValue(new Error("alguém salvou"))
  api.getProfile.mockResolvedValue(profile({ skills: [item({ version: 3 })] }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar skill" }))
  expect((await screen.findByRole("alert")).textContent).toContain("Alguém salvou outra versão")
  await userEvent.click(screen.getByRole("button", { name: "Voltar para Perfis e skills" }))
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Descartar" }))
  expect(await screen.findByText("O que o agente vai receber")).toBeTruthy()
})

it("no perfil do time, o membro lê e dispensa, sem editar", async () => {
  const team = { ...TEAM_WEB, can: [...TEAM_WEB.can, "team:profile"] }
  api.listTeams.mockResolvedValue([{ ...team, policy: {}, members: 2 }])
  const teamProfile = profile({ level: "team", teamId: "team-web", canEdit: false, skills: [item({ level: "team" })] })
  api.getProfile.mockImplementation(async (level: string) => (level === "me" ? profile() : teamProfile))
  api.previewProfile.mockResolvedValue({
    instructions: [instructions("x", { level: "organization" })],
    skills: [
      composed({ level: "organization", id: "o1" }),
      composed({ level: "team", state: "hidden", hiddenBy: "o1" }),
    ],
    mcpServers: [
      { id: "m1", level: "team", name: "docs", description: "Busca" },
      { id: "m2", level: "organization", name: "fora", description: "Busca", blocked: "network" },
    ],
    context: "tudo",
  })
  renderWithQuery(<ProfilesSection />, { teams: [team] })
  await pick("Perfil", "Time Web")
  expect(await screen.findByText("Nenhuma instrução neste perfil.")).toBeTruthy()
  const row = await screen.findByRole("button", { name: /^deploy.*escondida pela da organização/ })
  await userEvent.click(row)
  await userEvent.click(await screen.findByRole("switch", { name: "Usar nos meus agentes" }))
  await waitFor(() => expect(api.dismissSkill).toHaveBeenCalledWith("p1", true))
  for (const name of ["Editar", "Nova skill", "Importar"]) expect(screen.queryByRole("button", { name })).toBeNull()
  expect(screen.queryByText("Regras do time")).toBeNull()

  // A prévia já abre no time escolhido, e muda com o blueprint.
  const parts = screen.getByRole("list", { name: "Partes do perfil" })
  expect(within(parts).getAllByText("Time Web")).toHaveLength(2)
  expect(within(parts).getByText("servidor MCP")).toBeTruthy()
  expect(within(parts).getByText("servidor MCP com o destino bloqueado pela rede")).toBeTruthy()
  expect(within(parts).getAllByText("vai para o agente")).toHaveLength(2)
  await pick("Blueprint", "Linux")
  await waitFor(() => expect(api.previewProfile).toHaveBeenCalledWith("team-web", "linux"))
  await pick("Time da sandbox", "Nenhum")
  await waitFor(() => expect(api.previewProfile).toHaveBeenCalledWith("", "linux"))
})

it("a organização define as regras e torna skills obrigatórias", async () => {
  api.getProfile.mockImplementation(async (level: string) =>
    level === "me"
      ? profile()
      : profile({ level: "organization", skills: [item({ level: "organization", required: true, commands: true })] })
  )
  renderWithQuery(<ProfilesSection />, { can: ADMIN_CAN })
  await pick("Perfil", "Organização")
  const form = await screen.findByRole("form", { name: "Regras dos perfis" })
  await userEvent.click(within(form).getByRole("switch", { name: "Skills com scripts e comandos" }))
  await userEvent.click(within(form).getByRole("switch", { name: "Skills pessoais" }))
  await userEvent.click(within(form).getByRole("button", { name: "Descartar mudanças" }))
  await userEvent.click(within(form).getByRole("switch", { name: "Skills com scripts e comandos" }))
  for (const [label, value] of [
    ["Skills por perfil", "10"],
    ["Arquivos por skill", "20"],
    ["Tamanho de cada arquivo, em KB", "64"],
    ["Tamanho de cada perfil, em KB", "512"],
  ]) {
    await userEvent.clear(within(form).getByLabelText(label))
    await userEvent.type(within(form).getByLabelText(label), value)
  }
  await userEvent.click(within(form).getByRole("button", { name: "Salvar regras" }))
  await waitFor(() =>
    expect(api.setProfilePolicy).toHaveBeenCalledWith({
      personalSkills: true,
      commands: true,
      personalPlaybooks: true,
      maxPlaybooks: 50,
      maxSkills: 10,
      maxFiles: 20,
      maxFileKb: 64,
      maxLevelKb: 512,
      personalMcp: true,
      mcpLogins: true,
      maxMcpServers: 10,
      maxMcpKb: 1024,
      mcpSeconds: 60,
    })
  )
  expect(screen.getByText("traz comandos")).toBeTruthy()
  await openSkill()
  // Obrigatória não se dispensa.
  expect(screen.queryByRole("switch", { name: "Usar nos meus agentes" })).toBeNull()
  await userEvent.click(await screen.findByRole("switch", { name: "Obrigatória" }))
  await waitFor(() => expect(api.setSkillState).toHaveBeenCalledWith("p1", { enabled: true, required: false }))
})

it("o time só restringe o que a organização deixa", async () => {
  api.listTeams.mockResolvedValue([{ ...TEAM_WEB, can: ["team:profile", "team:edit"], policy: {}, members: 1 }])
  api.setTeamProfilePolicy.mockResolvedValue(undefined)
  renderWithQuery(<ProfilesSection />, { can: ADMIN_CAN })
  await pick("Perfil", "Time Web")
  expect(await screen.findByText(/Desligado para toda a organização/)).toBeTruthy()
  await userEvent.click(screen.getByRole("switch", { name: "Skills pessoais" }))
  await waitFor(() =>
    expect(api.setTeamProfilePolicy).toHaveBeenCalledWith("team-web", {
      personalSkills: false,
      commands: true,
      personalPlaybooks: true,
      personalMcp: true,
      mcpLogins: true,
    })
  )
})

it("quem não opera agentes só lê o perfil da organização", async () => {
  api.getProfile.mockResolvedValue(
    profile({ level: "organization", canEdit: false, skills: [item({ enabled: false })] })
  )
  renderWithQuery(<ProfilesSection />, { can: ["audit:read", "organization:profile"] })
  expect(await screen.findByText("desligada")).toBeTruthy()
  expect(api.getProfile).toHaveBeenCalledWith("organization")
  expect(api.previewProfile).not.toHaveBeenCalled()
  expect(screen.queryByText("O que o agente vai receber")).toBeNull()
})

it("diz quando as skills pessoais estão desligadas e quando algo não carrega", async () => {
  api.getProfile.mockResolvedValue(profile({ policy: { ...POLICY, personalSkills: false }, skills: [item()] }))
  api.previewProfile.mockRejectedValue(new Error("sem prévia"))
  api.listTeams.mockRejectedValue(new Error("sem times"))
  api.getProfileItem.mockRejectedValue(new Error("sem skill"))
  const view = renderWithQuery(<ProfilesSection />)
  expect(await screen.findByText(/desligou as skills pessoais/)).toBeTruthy()
  expect(await screen.findByText("Não foi possível carregar a prévia: sem prévia")).toBeTruthy()
  expect(await screen.findByText("Não foi possível carregar os times: sem times")).toBeTruthy()
  await openSkill()
  expect(await screen.findByText("Não foi possível carregar a skill: sem skill")).toBeTruthy()
  for (const b of screen.getAllByRole("button", { name: "Tentar de novo" })) await userEvent.click(b)
  view.unmount()

  api.getProfile.mockRejectedValue(new Error("fora do ar"))
  api.getProfilePolicy.mockRejectedValue(new Error("sem regras"))
  renderWithQuery(<ProfilesSection />, { can: ADMIN_CAN })
  expect(await screen.findByText("Não foi possível carregar o perfil: fora do ar")).toBeTruthy()
  await pick("Perfil", "Organização")
  expect(await screen.findByText("Não foi possível carregar as regras: sem regras")).toBeTruthy()
  for (const b of screen.getAllByRole("button", { name: "Tentar de novo" })) await userEvent.click(b)
})

it("duplica uma skill com outro nome no SKILL.md", async () => {
  api.getProfile.mockResolvedValue(profile({ skills: [item()] }))
  api.createSkill.mockResolvedValue(item({ id: "p2", name: "deploy-copia" }))
  renderWithQuery(<ProfilesSection />)
  await openSkill()
  const duplicate = async () => {
    await waitFor(() => expect(screen.getByRole("button", { name: "Duplicar a skill deploy" })).toBeEnabled())
    await userEvent.click(screen.getByRole("button", { name: "Duplicar a skill deploy" }))
    return screen.getByRole("textbox", { name: "Conteúdo de SKILL.md" }) as HTMLTextAreaElement
  }
  const box = await duplicate()
  expect(box).toHaveFocus()
  expect(box.value.slice(box.selectionStart, box.selectionEnd)).toBe("deploy-copia")
  await userEvent.keyboard("{Escape}")
  expect(await screen.findByRole("button", { name: "Duplicar a skill deploy" })).toHaveFocus()

  // Depois de mexer, Esc pergunta antes de descartar.
  await duplicate()
  await userEvent.keyboard("publicar{Escape}")
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Cancelar" }))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
  await userEvent.click(screen.getByRole("button", { name: "Salvar skill" }))
  await waitFor(() =>
    expect(api.createSkill).toHaveBeenCalledWith("me", {
      "SKILL.md": SKILL_MD.replace("name: deploy", "name: publicar"),
      "ref/api.md": "rotas",
    })
  )
  expect(api.updateSkill).not.toHaveBeenCalled()
})

it("quem deixou de operar agentes acha o próprio perfil enquanto houver uma credencial lá", async () => {
  const left = {
    id: "m1",
    level: "person",
    name: "meu",
    description: "Busca",
    url: "https://mcp.example.com/mcp",
    headers: ["Authorization"],
    tools: [],
    enabled: true,
    unattended: false,
    ready: true,
    changed: [],
    version: 2,
  }
  const of = (items: unknown[]) => ({ items, canEdit: false, canDelete: true, limit: 10, allowed: true })
  api.listMcpServers.mockImplementation(async (level: string) => of(level === "me" ? [left] : []))
  api.getProfile.mockResolvedValue(profile({ canEdit: false }))
  api.deleteMcpServer = vi.fn().mockResolvedValue(undefined)
  renderWithQuery(<ProfilesSection />, { can: ["audit:read"] })
  await pick("Perfil", "Seu perfil")
  expect(screen.getByText(/Ficou de quando você usava agentes/)).toBeTruthy()
  await userEvent.click(await screen.findByRole("button", { name: /^meu/ }))
  await userEvent.click(screen.getByRole("button", { name: "Apagar o servidor meu" }))
  await userEvent.click(await screen.findByRole("button", { name: "Apagar" }))
  await waitFor(() => expect(api.deleteMcpServer).toHaveBeenCalledWith("m1"))
})

it("de volta do login, mostra o perfil do servidor e as conexões da pessoa", async () => {
  window.history.replaceState(null, "", "/?mcp_login=mca-1")
  api.getMcpAuthorization.mockResolvedValue({ state: "connected", server: "docs", level: "organization" })
  api.listMcpLogins.mockResolvedValue([
    {
      serverId: "m1",
      server: "docs",
      level: "organization",
      url: "https://mcp.example.com/mcp",
      issuer: "https://login.example.com",
      idle: true,
      state: "connected",
      scopes: [],
      wanted: [],
      unattended: false,
    },
  ])
  api.getProfile.mockResolvedValue(profile())
  const view = renderWithQuery(<ProfilesSection />)
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Conectado a docs", expect.anything()))
  await waitFor(() => expect(api.listMcpServers).toHaveBeenCalledWith("organization"))
  expect(window.location.search).toBe("")
  view.unmount()
  renderWithQuery(<ProfilesSection />)
  const own = within(await screen.findByRole("list", { name: "Suas conexões" }))
  expect(own.getByText("sem uso")).toBeTruthy()
  expect(own.getByRole("button", { name: "Desfazer a conexão a docs" })).toBeTruthy()
  expect(own.queryByRole("button", { name: /^Conectar/ })).toBeNull()
})

it("uma conexão parada vem antes de tudo, em qualquer perfil", async () => {
  const login = {
    serverId: "mcp-1",
    server: "docs",
    level: "organization" as const,
    url: "https://docs.example.com/mcp",
    issuer: "https://login.example.com",
    idle: false,
    state: "reconnect" as const,
    scopes: [],
    wanted: [],
    unattended: false,
  }
  api.listMcpLogins.mockResolvedValue([login])
  api.getProfile.mockResolvedValue(profile())
  renderWithQuery(<ProfilesSection />)
  const own = await screen.findByRole("list", { name: "Suas conexões" })
  expect(within(own).getByRole("button", { name: "Conectar de novo a docs" })).toBeTruthy()
  const level = screen.getByRole("combobox", { name: "Perfil" })
  expect(own.compareDocumentPosition(level) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(screen.getAllByRole("list", { name: "Suas conexões" })).toHaveLength(1)
})

it.each([
  ["?mcp_login=mca-1", "Você não se conectou a docs", "Você não autorizou o acesso, e nada mudou."],
  ["?mcp_login_error=<script>", "O login não foi concluído", /venceu ou já foi usada/],
])("diz por que o login não valeu: %s", async (search, title, message) => {
  window.history.replaceState(null, "", `/${search}`)
  api.getMcpAuthorization.mockResolvedValue({
    state: "failed",
    message: "Você não autorizou o acesso, e nada mudou.",
    server: "docs",
    level: "person",
  })
  api.getProfile.mockResolvedValue(profile())
  renderWithQuery(<ProfilesSection />)
  expect(await screen.findByText(title)).toBeTruthy()
  expect(screen.getByText(message)).toBeTruthy()
  expect(toast.success).not.toHaveBeenCalled()
})

it("quem deixou de operar agentes ainda chega às próprias conexões", async () => {
  api.getProfile.mockResolvedValue(profile({ level: "organization", canEdit: false }))
  api.listMcpLogins.mockResolvedValue([{ serverId: "m1", server: "docs", scopes: [], wanted: [] }])
  renderWithQuery(<ProfilesSection />, { can: ["organization:profile"] })
  await screen.findByText("Vai para as sandboxes de todas as pessoas.")
  await userEvent.click(screen.getByRole("combobox", { name: "Perfil" }))
  expect(await screen.findByRole("option", { name: "Seu perfil" })).toBeTruthy()
})
