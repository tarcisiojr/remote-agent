import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Playbook, UsablePlaybook } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { NewSandboxPopover } from "../sandboxes/new-sandbox-popover"
import { NewSessionPopover } from "../sessions/new-session-popover"

const { api, toast } = vi.hoisted(() => ({
  api: Object.fromEntries(
    [
      "listAgents",
      "listBlueprints",
      "listTeams",
      "listConnections",
      "getPolicy",
      "createSession",
      "createSandbox",
      "getSandboxBrief",
      "getSandboxPrompt",
      "listPlaybooks",
      "renderPlaybook",
    ].map((name) => [name, vi.fn()])
  ),
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("sonner", () => ({ toast }))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

const usable = (id: string, playbook: Partial<Playbook>, p: Partial<UsablePlaybook> = {}) => ({
  id,
  level: "organization",
  kind: "playbook",
  version: 4,
  name: playbook.name,
  description: playbook.description ?? "",
  ...p,
  playbook: { description: "", text: "", fields: [], ...playbook },
})
const DEFECT = usable("p1", {
  name: "Corrigir",
  description: "Com um teste",
  fields: [
    { key: "sintoma", label: "Sintoma", type: "text", required: true },
    { key: "nivel", label: "Nível", type: "choice", options: ["alto", "baixo"], required: false },
  ],
  agent: "opencode",
  blueprint: "go",
})
const agent = (id: string, prompt = "argument") => ({ id, name: id, prompt, enabled: true, default: id === "claude" })

beforeEach(() => {
  vi.resetAllMocks()
  api.listAgents.mockResolvedValue([agent("claude"), agent("opencode"), agent("mudo", "none")])
  api.listBlueprints.mockResolvedValue([{ id: "go", name: "Go" }])
  api.listTeams.mockResolvedValue([])
  api.listConnections.mockResolvedValue([])
  api.createSession.mockResolvedValue({ name: "s1" })
  api.createSandbox.mockResolvedValue({ id: "sbx-9" })
  api.getSandboxBrief.mockResolvedValue(null)
  api.getSandboxPrompt.mockResolvedValue(null)
  api.listPlaybooks.mockResolvedValue([DEFECT, usable("p2", { name: "Do outro time" }, { level: "team", teamId: "x" })])
  api.renderPlaybook.mockResolvedValue("Corrija: caiu")
})

async function session(first = true) {
  renderWithQuery(
    <NewSessionPopover
      sandboxId="sbx-1"
      teamId="web"
      first={first}
      trigger={<button>Nova</button>}
      onCreated={vi.fn()}
    />
  )
  await userEvent.click(screen.getByRole("button", { name: "Nova" }))
  return within(await screen.findByRole("dialog", { name: "Nova sessão" }))
}
const pick = async (panel: ReturnType<typeof within>, label: string, option: string) => {
  await userEvent.click(await panel.findByLabelText(label))
  await userEvent.click(await screen.findByRole("option", { name: option }))
}
const create = (panel: ReturnType<typeof within>) =>
  userEvent.click(panel.getByRole("button", { name: "Criar sessão" }))

it("mostra o pedido pronto antes de enviar, e é o texto da tela que vai", async () => {
  const panel = await session()
  await userEvent.click(await panel.findByLabelText("Playbook"))
  expect(screen.queryByRole("option", { name: "Do outro time" })).toBeNull()
  await userEvent.click(await screen.findByRole("option", { name: "Corrigir" }))
  expect(panel.getByLabelText("Agente")).toHaveTextContent("opencode")
  const show = panel.getByRole("button", { name: "Ver o pedido pronto" })
  expect(show).toBeDisabled()
  expect(panel.getByText("Falta preencher: Sintoma.")).toBeVisible()
  await userEvent.type(panel.getByLabelText("Sintoma"), "caiu")
  await pick(panel, "Nível(opcional)", "alto")
  // Nada vai sem a pessoa ler.
  expect(panel.getByRole("button", { name: "Criar sessão" })).toBeDisabled()
  await userEvent.click(show)
  const text = await panel.findByLabelText("Pedido que o agente recebe")
  expect(api.renderPlaybook).toHaveBeenCalledWith("p1", {
    version: 4,
    values: { sintoma: "caiu", nivel: "alto" },
    teamId: "web",
  })
  expect(text).toHaveFocus()
  await userEvent.type(text, " agora")
  await create(panel)
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, "opencode", {
    prompt: "Corrija: caiu agora",
    playbookId: "p1",
  })
})

it("mexer num campo descarta o texto, e o erro do servidor aparece no lugar", async () => {
  const panel = await session()
  await pick(panel, "Playbook", "Corrigir")
  await userEvent.type(panel.getByLabelText("Sintoma"), "caiu")
  await userEvent.click(panel.getByRole("button", { name: "Ver o pedido pronto" }))
  await panel.findByLabelText("Pedido que o agente recebe")
  await userEvent.type(panel.getByLabelText("Sintoma"), "!")
  expect(panel.queryByLabelText("Pedido que o agente recebe")).toBeNull()
  api.renderPlaybook.mockRejectedValue(new Error("o pedido passa de 8000 caracteres"))
  await userEvent.click(panel.getByRole("button", { name: "Ver o pedido pronto" }))
  expect(await panel.findByText("o pedido passa de 8000 caracteres")).toBeVisible()
  // Sem o playbook, a sugestão dele também sai.
  await pick(panel, "Playbook", "Nenhum")
  await create(panel)
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, undefined, {})
})

it("sem campos, o texto aparece assim que se escolhe", async () => {
  api.listPlaybooks.mockResolvedValue([usable("p3", { name: "Revisar" })])
  const panel = await session()
  await pick(panel, "Playbook", "Revisar")
  expect(await panel.findByLabelText("Pedido que o agente recebe")).toHaveValue("Corrija: caiu")
})

it("a primeira sessão começa com o pedido escolhido ao criar a sandbox", async () => {
  api.getSandboxPrompt.mockResolvedValue({ text: "Atualize tudo" })
  const panel = await session()
  const box = await panel.findByRole("checkbox", { name: "Começar com o pedido escolhido ao criar" })
  expect(box).toBeChecked()
  expect(panel.getByLabelText("Pedido escolhido ao criar")).toHaveTextContent("Atualize tudo")
  await create(panel)
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, undefined, { withPrompt: true })
})

it("uma sessão começa com uma mensagem só", async () => {
  api.getSandboxPrompt.mockResolvedValue({ text: "Atualize tudo" })
  api.getSandboxBrief.mockResolvedValue({ fromName: "Ana", text: "Falta o teste", createdAt: "2026-12-22T10:00:00Z" })
  const panel = await session()
  const saved = await panel.findByRole("checkbox", { name: "Começar com o pedido escolhido ao criar" })
  const brief = await panel.findByRole("checkbox", { name: "Começar com o resumo de Ana" })
  expect(brief).toBeChecked()
  await userEvent.click(saved)
  expect(brief).not.toBeChecked()
  await userEvent.click(saved)
  await create(panel)
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, undefined, {})
})

it("o agente que não recebe mensagem fica com o texto para copiar e sem playbooks", async () => {
  api.getSandboxPrompt.mockResolvedValue({ text: "Atualize tudo" })
  const panel = await session()
  await pick(panel, "Agente", "mudo")
  expect(panel.getByText(/por isso não usa playbooks/)).toBeVisible()
  expect(panel.queryByLabelText("Playbook")).toBeNull()
  await userEvent.click(panel.getByRole("button", { name: "Copiar" }))
  await create(panel)
  expect(api.createSession).toHaveBeenCalledWith("sbx-1", undefined, "mudo", {})
})

it("a lista que não carrega não impede de criar a sessão", async () => {
  api.listPlaybooks.mockRejectedValue(new Error("caiu"))
  const panel = await session()
  expect(await panel.findByText(/Dá para continuar sem eles/)).toBeVisible()
  await create(panel)
  expect(api.createSession).toHaveBeenCalled()
})

it("a sandbox guarda o pedido e aproveita o blueprint sugerido", async () => {
  renderWithQuery(<NewSandboxPopover />)
  await userEvent.click(screen.getByRole("button", { name: "Nova sandbox" }))
  const panel = within(await screen.findByRole("dialog", { name: "Nova sandbox" }))
  await waitFor(() => expect(api.listBlueprints).toHaveBeenCalled())
  await pick(panel, "Playbook", "Corrigir")
  await waitFor(() => expect(panel.getByLabelText("Blueprint")).toHaveTextContent("Go"))
  expect(panel.getByRole("button", { name: "Criar sandbox" })).toBeDisabled()
  await userEvent.type(panel.getByLabelText("Sintoma"), "caiu")
  await userEvent.click(panel.getByRole("button", { name: "Ver o pedido pronto" }))
  await panel.findByLabelText("Pedido que o agente recebe")
  await userEvent.click(panel.getByRole("button", { name: "Criar sandbox" }))
  expect(api.createSandbox).toHaveBeenCalledWith(
    expect.objectContaining({ blueprint: "go", prompt: "Corrija: caiu", playbookId: "p1" })
  )
})

it("o agente sugerido chega à primeira sessão, e a pessoa pode trocar", async () => {
  api.getSandboxPrompt.mockResolvedValue({ text: "Atualize tudo", agent: "opencode" })
  const panel = await session()
  await waitFor(() => expect(panel.getByLabelText("Agente")).toHaveTextContent("opencode"))
  await create(panel)
  expect(api.createSession).toHaveBeenLastCalledWith("sbx-1", undefined, "opencode", { withPrompt: true })
  await userEvent.click(screen.getByRole("button", { name: "Nova" }))
  const again = within(await screen.findByRole("dialog", { name: "Nova sessão" }))
  await pick(again, "Agente", "O do ambiente")
  await create(again)
  expect(api.createSession).toHaveBeenLastCalledWith("sbx-1", undefined, undefined, { withPrompt: true })
})

it("trocar de playbook desfaz as sugestões do anterior, e não o que a pessoa escolheu", async () => {
  api.listBlueprints.mockResolvedValue([
    { id: "go", name: "Go" },
    { id: "node", name: "Node" },
  ])
  api.listPlaybooks.mockResolvedValue([
    usable("a", { name: "A", blueprint: "go", repoUrl: "https://example.com/acme/a" }),
    usable("b", { name: "B", repoUrl: "https://example.com/acme/b" }),
  ])
  renderWithQuery(<NewSandboxPopover />)
  await userEvent.click(screen.getByRole("button", { name: "Nova sandbox" }))
  const panel = within(await screen.findByRole("dialog", { name: "Nova sandbox" }))
  const repo = panel.getByLabelText("Repositório")
  await pick(panel, "Playbook", "A")
  await waitFor(() => expect(panel.getByLabelText("Blueprint")).toHaveTextContent("Go"))
  expect(repo).toHaveValue("https://example.com/acme/a")
  await pick(panel, "Playbook", "B")
  expect(repo).toHaveValue("https://example.com/acme/b")
  expect(panel.getByLabelText("Blueprint")).not.toHaveTextContent("Go")
  await pick(panel, "Playbook", "Nenhum")
  expect(repo).toHaveValue("")
  await userEvent.type(repo, "https://example.com/acme/meu")
  await pick(panel, "Playbook", "A")
  await pick(panel, "Playbook", "Nenhum")
  expect(repo).toHaveValue("https://example.com/acme/meu")
})
