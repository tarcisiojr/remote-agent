import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Playbook, Profile, ProfileItem } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { ProfilesSection } from "./profiles-section"

const { api, toast } = vi.hoisted(() => ({
  api: Object.fromEntries(
    [
      "listTeams",
      "listBlueprints",
      "listAgents",
      "getProfile",
      "getProfileItem",
      "previewProfile",
      "getProfilePolicy",
      "deleteProfileItem",
      "listProfileVersions",
      "listPlaybookExamples",
      "listMcpServers",
      "listMcpLogins",
      "getMcpAuthorization",
      "createPlaybook",
      "updatePlaybook",
      "getPlaybookUses",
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
  personalMcp: true,
  mcpLogins: true,
  maxMcpServers: 10,
  maxMcpKb: 1024,
  mcpSeconds: 60,
  maxLevelKb: 1024,
}
const DEFECT: Playbook = {
  name: "Corrigir um defeito",
  description: "Com um teste",
  text: "Corrija {{sintoma}}",
  fields: [{ key: "sintoma", label: "O que acontece", type: "text", required: true }],
  blueprint: "antigo",
}
const item = (p: Partial<ProfileItem> = {}): ProfileItem => ({
  id: "p1",
  level: "person",
  kind: "playbook",
  name: DEFECT.name,
  description: DEFECT.description,
  enabled: true,
  required: false,
  commands: false,
  version: 2,
  hash: "abc123",
  size: 100,
  authorId: "ana",
  authorName: "Ana",
  savedAt: "2026-12-20T12:00:00Z",
  uses: 3,
  ...p,
})
const profile = (p: Partial<Profile> = {}): Profile => ({
  level: "person",
  canEdit: true,
  instructions: null,
  skills: [],
  playbooks: [item()],
  dismissed: [],
  policy: POLICY,
  size: 0,
  ...p,
})

beforeEach(() => {
  vi.resetAllMocks()
  api.listTeams.mockResolvedValue([])
  api.listBlueprints.mockResolvedValue([{ id: "go", name: "Go" }])
  api.listAgents.mockResolvedValue([{ id: "claude", name: "Claude Code", enabled: true }])
  api.getProfile.mockResolvedValue(profile())
  api.getProfileItem.mockResolvedValue(item({ playbook: DEFECT }))
  api.previewProfile.mockResolvedValue({ instructions: [], skills: [], mcpServers: [], context: "" })
  api.listMcpServers.mockResolvedValue({ items: [], canEdit: false, limit: 10, allowed: true })
  api.listAgents.mockResolvedValue([])
  api.getPlaybookUses.mockResolvedValue({ uses: [], others: 0 })
  api.createPlaybook.mockResolvedValue(item())
  api.updatePlaybook.mockResolvedValue(item({ version: 3 }))
  api.deleteProfileItem.mockResolvedValue(undefined)
})

const openRow = async () =>
  userEvent.click(await screen.findByRole("button", { name: /^Corrigir um defeito.*usado 3 vezes/ }))
const save = () => userEvent.click(screen.getByRole("button", { name: "Salvar playbook" }))

it("explica a diferença e cria um playbook com os campos que o texto cita", async () => {
  api.getProfile.mockResolvedValue(profile({ playbooks: [] }))
  renderWithQuery(<ProfilesSection />)
  expect(await screen.findByText(/um playbook é um pedido que alguém escolhe fazer agora/)).toBeVisible()
  await userEvent.click(screen.getByRole("button", { name: "Novo playbook" }))
  expect(screen.getByRole("heading", { name: "Novo playbook" })).toHaveFocus()
  await userEvent.type(screen.getByLabelText("Nome"), "Portar")
  const text = screen.getByLabelText("Pedido")
  await userEvent.type(text, "Porte {{{{alvo}} em {{{{Modo}}")
  expect(screen.getByText(/Mude o nome {{Modo}}/)).toBeVisible()
  expect(screen.getByRole("button", { name: "Salvar playbook" })).toBeDisabled()
  await userEvent.clear(text)
  await userEvent.type(text, "Porte {{{{alvo}} em {{{{modo}}")
  const [first, second] = within(screen.getByRole("group", { name: "Campos a preencher" })).getAllByRole("listitem")
  await userEvent.type(within(first).getByLabelText("Rótulo"), "Alvo")
  await userEvent.type(within(second).getByLabelText("Rótulo"), "Modo")
  await userEvent.click(within(second).getByLabelText("Tipo"))
  await userEvent.click(await screen.findByRole("option", { name: "Escolha" }))
  expect(within(second).getByText("Escreva pelo menos duas opções diferentes.")).toBeVisible()
  await userEvent.type(within(second).getByLabelText("Opções, uma por linha"), "rápido{Enter}{Enter}completo")
  await userEvent.click(within(second).getByLabelText("Valor inicial (opcional)"))
  await userEvent.click(await screen.findByRole("option", { name: "completo" }))
  await userEvent.click(within(first).getByRole("checkbox", { name: "Obrigatório" }))
  await userEvent.click(screen.getByLabelText("Blueprint"))
  await userEvent.click(await screen.findByRole("option", { name: "Go" }))
  await save()
  expect(api.createPlaybook).toHaveBeenCalledWith("me", {
    name: "Portar",
    description: "",
    text: "Porte {{alvo}} em {{modo}}",
    fields: [
      { key: "alvo", label: "Alvo", type: "text", required: false, initial: undefined, options: undefined },
      {
        key: "modo",
        label: "Modo",
        type: "choice",
        required: true,
        initial: "completo",
        options: ["rápido", "completo"],
      },
    ],
    repoUrl: undefined,
    blueprint: "go",
  })
  await waitFor(() => expect(screen.getByLabelText("Perfil")).toHaveFocus())
})

it("só traz um exemplo se a pessoa quiser, e não grava antes de ela conferir", async () => {
  api.listPlaybookExamples.mockRejectedValueOnce(new Error("sem rede")).mockResolvedValue([DEFECT])
  renderWithQuery(<ProfilesSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Exemplos" }))
  await userEvent.click(await screen.findByRole("menuitem", { name: /Tentar de novo/ }))
  await userEvent.click(await screen.findByRole("menuitem", { name: /Corrigir um defeito/ }))
  expect(screen.getByRole("heading", { name: "Conferir o exemplo" })).toBeVisible()
  expect(api.createPlaybook).not.toHaveBeenCalled()
  // O que o servidor recusa, como uma credencial no texto, aparece junto do botão.
  api.createPlaybook.mockRejectedValue(new Error("o playbook parece conter uma credencial"))
  await save()
  expect(await screen.findByText("o playbook parece conter uma credencial")).toBeVisible()
  expect(screen.getByLabelText("Pedido")).toHaveValue(DEFECT.text)
})

it("lê e edita, com a versão que abriu, e pergunta antes de descartar", async () => {
  renderWithQuery(<ProfilesSection />)
  await openRow()
  expect(await screen.findByLabelText(`Conteúdo de ${DEFECT.name}`)).toHaveTextContent("Corrija {{sintoma}}")
  await userEvent.click(screen.getByRole("button", { name: "Editar" }))
  expect(screen.getByRole("button", { name: "Salvar playbook" })).toBeDisabled()
  // O blueprint sugerido que não existe mais não some sem a pessoa ver.
  expect(screen.getByLabelText("Blueprint")).toHaveTextContent("antigo")
  await userEvent.type(screen.getByLabelText("Descrição (opcional)"), "!")
  await userEvent.type(screen.getByLabelText("Repositório"), "nada")
  expect(screen.getByRole("button", { name: "Salvar playbook" })).toBeDisabled()
  await userEvent.clear(screen.getByLabelText("Repositório"))
  await userEvent.click(screen.getByRole("button", { name: "Voltar para Perfis e skills" }))
  await userEvent.click(await screen.findByRole("button", { name: "Cancelar" }))
  await save()
  expect(api.updatePlaybook).toHaveBeenCalledWith(
    "p1",
    expect.objectContaining({ description: "Com um teste!", fields: [expect.objectContaining({ key: "sintoma" })] }),
    2
  )
})

it("não passa por cima de quem salvou no meio da edição", async () => {
  api.updatePlaybook.mockRejectedValue(new Error("Alguém salvou outra versão"))
  renderWithQuery(<ProfilesSection />)
  await openRow()
  await userEvent.click(await screen.findByRole("button", { name: "Editar" }))
  await userEvent.type(screen.getByLabelText("Descrição (opcional)"), "!")
  api.getProfile.mockResolvedValue(profile({ playbooks: [item({ version: 3 })] }))
  await save()
  expect(await screen.findByRole("button", { name: "Descartar a minha e ver a nova" })).toBeVisible()
  expect(screen.getByRole("button", { name: "Salvar playbook" })).toBeDisabled()
})

it("duplica com outro nome, sem levar a contagem", async () => {
  renderWithQuery(<ProfilesSection />)
  await openRow()
  await userEvent.click(await screen.findByRole("button", { name: /Duplicar o playbook/ }))
  expect(screen.getByLabelText("Nome")).toHaveValue("Corrigir um defeito (cópia)")
  await save()
  expect(api.createPlaybook).toHaveBeenCalledWith(
    "me",
    expect.objectContaining({ name: "Corrigir um defeito (cópia)" })
  )
  await waitFor(() => expect(screen.getByRole("button", { name: /Duplicar o playbook/ })).toHaveFocus())
})

it("mostra onde está em uso antes de excluir", async () => {
  api.getPlaybookUses.mockResolvedValue({
    uses: [
      { id: "t1", name: "Semanal", repoUrl: "", schedule: true, version: 1 },
      { id: "t2", name: "", repoUrl: "https://gitlab.com/acme/api", schedule: false, version: 2 },
    ],
    others: 1,
  })
  renderWithQuery(<ProfilesSection />)
  await openRow()
  const row = await screen.findByText("Roda sozinho em")
  expect(row.parentElement).toHaveTextContent(
    "Semanal · agendamento, na versão 1 (há uma mais nova)gitlab.com/acme/api · gatilho, na versão 2Mais 1 que você não vê."
  )
  await userEvent.click(screen.getByRole("button", { name: /Excluir o playbook/ }))
  expect(await screen.findByRole("alertdialog")).toHaveTextContent(
    "Em uso em 3 gatilhos ou agendamentos: Semanal, gitlab.com/acme/api, 1 que você não vê. Continuam com a versão que já têm"
  )
  await userEvent.click(screen.getByRole("button", { name: "Excluir" }))
  expect(api.deleteProfileItem).toHaveBeenCalledWith("p1")
})

it("sem saber onde está em uso, não deixa excluir no escuro", async () => {
  api.getPlaybookUses.mockRejectedValue(new Error("caiu"))
  renderWithQuery(<ProfilesSection />)
  await openRow()
  expect(await screen.findByText(/onde ele está em uso/)).toBeVisible()
  expect(screen.getByRole("button", { name: /Excluir o playbook/ })).toBeDisabled()
})

it("mostra o conteúdo de uma versão do histórico", async () => {
  api.listProfileVersions.mockResolvedValue([item(), item({ version: 1 })])
  renderWithQuery(<ProfilesSection />)
  await openRow()
  await userEvent.click(await screen.findByRole("button", { name: "Histórico" }))
  await userEvent.click(await screen.findByRole("button", { name: /^Versão 1/i }))
  expect(await screen.findAllByLabelText(`Conteúdo de ${DEFECT.name}`)).toHaveLength(2)
  expect(api.getProfileItem).toHaveBeenLastCalledWith("p1", 1)
})

it("com os pessoais desligados, só resta ler e excluir; quem não edita só lê", async () => {
  api.getProfile.mockResolvedValue(profile({ policy: { ...POLICY, personalPlaybooks: false } }))
  const { unmount } = renderWithQuery(<ProfilesSection />)
  expect(await screen.findByText(/desligou os playbooks pessoais/)).toBeVisible()
  expect(screen.queryByRole("button", { name: "Novo playbook" })).toBeNull()
  await openRow()
  await screen.findByLabelText(`Conteúdo de ${DEFECT.name}`)
  expect(screen.getByRole("button", { name: "Editar" })).toBeDisabled()
  await waitFor(() => expect(screen.getByRole("button", { name: /Excluir o playbook/ })).toBeEnabled())
  unmount()
  api.getProfile.mockResolvedValue(profile({ level: "organization", canEdit: false }))
  renderWithQuery(<ProfilesSection />)
  await openRow()
  await screen.findByLabelText(`Conteúdo de ${DEFECT.name}`)
  expect(screen.queryByRole("button", { name: "Editar" })).toBeNull()
})
