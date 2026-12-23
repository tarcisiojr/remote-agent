import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Blueprint, BlueprintDetail, BlueprintVersion, ImageCheck } from "@/lib/api"
import { OWNER_CAN, TEAM_WEB, renderWithQuery } from "@/test/render"
import { rowAction } from "@/test/row-menu"
import { BlueprintsSection } from "./blueprints-section"
import { proposalsLabel } from "./use-proposals"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listBlueprints: vi.fn(),
    deleteBlueprint: vi.fn(),
    getBlueprint: vi.fn(),
    getBlueprintNetwork: vi.fn(),
    setBlueprintNetwork: vi.fn(),
    updateBlueprint: vi.fn(),
    duplicateBlueprint: vi.fn(),
    restoreBlueprint: vi.fn(),
    listProposals: vi.fn(),
    listImageFindings: vi.fn(),
    approveProposal: vi.fn(),
    rejectProposal: vi.fn(),
    getUpkeep: vi.fn(),
    listRuns: vi.fn(),
    listConnections: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const bp = (p: Partial<Blueprint>): Blueprint => ({
  id: "bp-linux",
  name: "Linux + Claude",
  description: "Imagem base",
  sessionInit: "claude",
  memoryMb: 2048,
  source: "builtin",
  can: OWNER_CAN.blueprint,
  ...p,
})

const image = '{\n  "name": "api",\n  "image": "ra/base"\n}'

const detail = (p: Partial<BlueprintDetail> = {}): BlueprintDetail => ({
  ...bp({ id: "bp-api", name: "API", source: "snapshot" }),
  devcontainer: image,
  dockerfile: "",
  latestVersion: 2,
  version: 2,
  versions: [
    {
      version: 2,
      devcontainer: image,
      dockerfile: "",
      status: "ready",
      author: "Ana",
      createdAt: "2026-12-20T10:00:00Z",
    },
    {
      version: 1,
      devcontainer: "// sem imagem\n{}",
      dockerfile: "FROM x",
      status: "failed",
      author: "Ana",
      createdAt: "2026-12-19T10:00:00Z",
    },
  ],
  editable: true,
  canBuild: true,
  baseImage: "ra/base",
  ...p,
})

beforeEach(() => {
  vi.clearAllMocks()
  api.listBlueprints.mockResolvedValue([
    bp({}),
    bp({ id: "bp-api", name: "API", source: "snapshot" }),
    bp({ id: "bp-agente", name: "Do agente", source: "snapshot", private: true, repo: "github.com/dono/api" }),
  ])
  api.listProposals.mockResolvedValue([])
  api.getUpkeep.mockResolvedValue({ test: false, checks: [], editable: true })
  api.listRuns.mockResolvedValue([])
  api.getBlueprint.mockResolvedValue(detail())
  api.getBlueprintNetwork.mockResolvedValue({
    restricted: false,
    granted: [],
    hosts: [],
    revision: 0,
    warnings: [],
    editable: true,
    available: ["pypi.org"],
  })
  api.deleteBlueprint.mockResolvedValue(undefined)
  api.restoreBlueprint.mockResolvedValue(undefined)
  api.updateBlueprint.mockImplementation(async (_id: string, req: { devcontainer: string; dockerfile: string }) => ({
    version: { ...req, version: 3, status: "ready", author: "Ana", createdAt: "" },
    warnings: [],
  }))
  api.duplicateBlueprint.mockResolvedValue(bp({ id: "bp-copia", name: "Cópia" }))
})

it("conta as propostas no singular e no plural", () => {
  expect(proposalsLabel(1)).toBe("1 blueprint aguarda sua aprovação")
  expect(proposalsLabel(3)).toBe("3 blueprints aguardam sua aprovação")
})

it("separa os blueprints por origem e apaga um", async () => {
  renderWithQuery(<BlueprintsSection />)
  expect(await screen.findByText("github.com/dono/api")).toBeTruthy()
  expect(screen.getByText(/Só você os vê/)).toBeTruthy()
  await rowAction("blueprint API", "Apagar")
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Apagar" }))
  await waitFor(() => expect(api.deleteBlueprint).toHaveBeenCalledWith("bp-api"))
})

it("marca na lista só o que pede ação", async () => {
  api.listBlueprints.mockResolvedValue([
    bp({ id: "bp-a", name: "A", source: "snapshot", attention: "rejected" }),
    bp({ id: "bp-b", name: "B", source: "snapshot", attention: "paused" }),
    bp({ id: "bp-c", name: "C", source: "snapshot" }),
  ])
  renderWithQuery(<BlueprintsSection />)
  expect((await screen.findByText("A última versão não vale")).closest("li")).toHaveTextContent("A")
  expect(screen.getAllByText("Manutenção pausada")).toHaveLength(1)
})

it("orienta quando ainda não há blueprints salvos", async () => {
  api.listBlueprints.mockResolvedValue([bp({})])
  api.deleteBlueprint.mockRejectedValue(new Error("em uso"))
  renderWithQuery(<BlueprintsSection />)
  expect(await screen.findByText(/Nenhum ainda. Ao terminar/)).toBeTruthy()
  expect(screen.getByText(/Salvar como blueprint/)).toBeTruthy()
})

it("edita, salva e volta para a lista", async () => {
  renderWithQuery(<BlueprintsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Abrir blueprint API" }))
  const dev = await screen.findByLabelText("devcontainer.json")
  expect(screen.getByText("falhou")).toBeTruthy()
  expect(screen.getByText("em vigor")).toBeTruthy()

  await userEvent.click(screen.getByRole("button", { name: "Adicionar Dockerfile" }))
  expect((screen.getByLabelText("Dockerfile") as HTMLTextAreaElement).value).toContain("FROM ra/base")
  expect((dev as HTMLTextAreaElement).value).toContain('"dockerfile": "Dockerfile"')
  await userEvent.click(screen.getByRole("button", { name: "Descartar alterações" }))
  expect(screen.queryByLabelText("Dockerfile")).toBeNull()

  await userEvent.click(screen.getByRole("button", { name: "Trazer a versão 1 para o editor" }))
  expect((screen.getByLabelText("Dockerfile") as HTMLTextAreaElement).value).toBe("FROM x")
  await userEvent.click(screen.getByRole("button", { name: "Remover Dockerfile" }))
  expect(toast.info).toHaveBeenCalledWith("Falta desligar o Dockerfile", expect.anything())

  await userEvent.click(screen.getByRole("button", { name: "Salvar versão" }))
  await waitFor(() =>
    expect(api.updateBlueprint).toHaveBeenCalledWith("bp-api", {
      devcontainer: "// sem imagem\n{}",
      dockerfile: "",
      baseVersion: 2,
    })
  )
  expect(toast.success).toHaveBeenCalledWith("Versão 3 salva", expect.anything())

  await userEvent.type(dev, " ")
  await userEvent.click(screen.getByRole("button", { name: "Blueprints" }))
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Descartar" }))
  expect(await screen.findByText("Catálogo da empresa")).toBeTruthy()
})

it("avisa quando a versão salva tem avisos ou falha", async () => {
  api.updateBlueprint.mockRejectedValueOnce(new Error("JSON inválido")).mockResolvedValueOnce({
    version: { devcontainer: "{}", dockerfile: "", version: 3, status: "building", author: "Ana", createdAt: "" },
    warnings: ["porta 22 ignorada"],
  })
  renderWithQuery(<BlueprintsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Abrir blueprint API" }))
  const dev = await screen.findByLabelText("devcontainer.json")
  await userEvent.type(dev, " ")
  await userEvent.click(screen.getByRole("button", { name: "Salvar versão" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível salvar", { description: "JSON inválido" })
  )
  await userEvent.click(screen.getByRole("button", { name: "Salvar versão" }))
  await waitFor(() =>
    expect(toast.warning).toHaveBeenCalledWith("Versão 3 salva, com avisos", { description: "porta 22 ignorada" })
  )
  expect(await screen.findByRole("button", { name: "Carregar versão 2" })).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Carregar versão 2" }))
})

it("duplica e restaura o original", async () => {
  api.getBlueprint.mockImplementation(async (id: string) => detail({ id, name: id === "bp-copia" ? "Cópia" : "API" }))
  renderWithQuery(<BlueprintsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Abrir blueprint API" }))
  await userEvent.click(await screen.findByRole("button", { name: "Restaurar original" }))
  await userEvent.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Restaurar original" })
  )
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Blueprint original restaurado"))
  await userEvent.click(screen.getByRole("button", { name: "Duplicar" }))
  expect(await screen.findByRole("heading", { name: "Cópia" })).toBeTruthy()
})

it("duplica pela lista e abre a cópia", async () => {
  api.getBlueprint.mockImplementation(async (id: string) => detail({ id, name: "Cópia" }))
  renderWithQuery(<BlueprintsSection />)
  await rowAction("blueprint API", "Duplicar")
  await waitFor(() => expect(screen.getByRole("heading", { name: "Cópia" })).toHaveFocus())
  expect(api.duplicateBlueprint).toHaveBeenCalledWith("bp-api")
})

it("avisa quando não consegue duplicar pela lista", async () => {
  api.duplicateBlueprint.mockRejectedValue(new Error("caiu"))
  renderWithQuery(<BlueprintsSection />)
  await rowAction("blueprint API", "Duplicar")
  await waitFor(() => expect(toast.error).toHaveBeenCalledWith("Não foi possível duplicar", { description: "caiu" }))
})

it("mostra o blueprint do catálogo só para leitura, com a construção em andamento", async () => {
  api.getBlueprint.mockResolvedValue(
    detail({
      source: "builtin",
      editable: false,
      version: undefined,
      dockerfile: "FROM ra/base",
      latestVersion: 3,
      versions: [
        {
          version: 3,
          devcontainer: "{}",
          dockerfile: "FROM ra/base",
          status: "building",
          log: "Step 1/3",
          author: "Bia",
          createdAt: "",
        },
      ],
    })
  )
  renderWithQuery(<BlueprintsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Abrir blueprint Linux + Claude" }))
  expect(await screen.findByText(/catálogo da empresa: só quem administra/)).toBeTruthy()
  expect(screen.getByText(/Construindo a imagem da versão 3/)).toBeTruthy()
  expect(screen.getByLabelText("Saída da construção").textContent).toBe("Step 1/3")
  expect(screen.getByText("Original em vigor.", { exact: false })).toBeTruthy()
  expect(screen.getByRole("button", { name: "Duplicar" })).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Remover Dockerfile" })).toBeNull()
})

it("avisa quando há versão mais nova e quando não consegue abrir", async () => {
  api.getBlueprint.mockResolvedValueOnce(detail({ latestVersion: 2 })).mockResolvedValue(detail({ latestVersion: 4 }))
  renderWithQuery(<BlueprintsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Abrir blueprint API" }))
  await screen.findByLabelText("devcontainer.json")
  await userEvent.click(screen.getByRole("button", { name: "Restaurar original" }))
  await userEvent.click(
    within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Restaurar original" })
  )
  await waitFor(() => expect(api.restoreBlueprint).toHaveBeenCalled())

  api.getBlueprint.mockRejectedValue(new Error("sumiu"))
  renderWithQuery(<BlueprintsSection />)
  await userEvent.click((await screen.findAllByRole("button", { name: "Abrir blueprint API" }))[0])
  expect(await screen.findByText("Não foi possível carregar o blueprint: sumiu")).toBeTruthy()
})

it("aprova e recusa propostas dos agentes, com o diff da mudança", async () => {
  api.listProposals.mockResolvedValue([
    {
      id: "pr-1",
      sandboxId: "sbx-1",
      name: "Node 22",
      description: "Ambiente com Node",
      context: "Rode pnpm install",
      setup: "pnpm install",
      createdAt: "",
    },
    {
      id: "pr-2",
      sandboxId: "sbx-2",
      name: "API",
      description: "",
      context: "",
      setup: "",
      blueprintId: "bp-api",
      devcontainer: '{\n  "name": "api",\n  "image": "ra/node"\n}',
      dockerfile: "",
      createdAt: "",
    },
  ])
  api.approveProposal.mockResolvedValue(bp({ name: "Node 22" }))
  api.rejectProposal.mockResolvedValue(undefined)
  const repoUrl = "https://gitlab.com/acme/api"
  api.getUpkeep.mockResolvedValue({ test: true, checks: [], editable: true, repoUrl, responsible: { name: "Bia" } })
  renderWithQuery(<BlueprintsSection />)
  expect(await screen.findByText("Aguardando sua aprovação")).toBeTruthy()
  expect(screen.getByLabelText(/Instruções que todo agente/).textContent).toBe("Rode pnpm install")
  const diff = await screen.findByLabelText("Mudanças em devcontainer.json")
  expect(diff.textContent).toContain('-   "image": "ra/base"')
  expect(diff.textContent).toContain('+   "image": "ra/node"')
  await userEvent.click(screen.getByRole("button", { name: "Aprovar e criar" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith('Blueprint "Node 22" criado', expect.anything()))
  await userEvent.click(screen.getAllByRole("button", { name: "Recusar" })[1])
  await waitFor(() => expect(api.rejectProposal).toHaveBeenCalledWith("pr-2"))
  // A versão aprovada é testada com a conta de quem aprova.
  expect(await screen.findByText(/Ao aprovar, o teste lê/)).toHaveTextContent("gitlab.com/acme/api com a sua conta")
  await userEvent.click(screen.getByRole("button", { name: "Aprovar mudança" }))
  expect(api.approveProposal).toHaveBeenLastCalledWith("pr-2", repoUrl)
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith('Mudança em "Node 22" aprovada', expect.anything()))
})

it("avisa quando não consegue ler as propostas, os blueprints ou o blueprint atual", async () => {
  api.listProposals.mockResolvedValue([
    {
      id: "pr-2",
      sandboxId: "s",
      name: "API",
      description: "",
      context: "",
      setup: "",
      blueprintId: "bp-x",
      createdAt: "",
    },
  ])
  api.getBlueprint.mockRejectedValue(new Error("sumiu"))
  api.approveProposal.mockRejectedValue(new Error("falhou"))
  api.listBlueprints.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<BlueprintsSection />)
  expect(await screen.findByText("Não foi possível carregar o blueprint atual: sumiu")).toBeTruthy()
  expect(await screen.findByText("Não foi possível carregar os blueprints: fora do ar")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Aprovar mudança" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())

  api.listProposals.mockRejectedValue(new Error("caiu"))
  renderWithQuery(<BlueprintsSection />)
  expect(await screen.findByText("Não foi possível carregar as propostas dos agentes: caiu")).toBeTruthy()
})

it("separa os dos times e só deixa apagar quem pode", async () => {
  api.listBlueprints.mockResolvedValue([
    bp({ id: "bp-t", name: "Do time", source: "snapshot", private: true, teamId: "team-web", can: ["blueprint:view"] }),
    bp({ id: "bp-m", name: "Meu", source: "snapshot" }),
  ])
  renderWithQuery(<BlueprintsSection />, { teams: [TEAM_WEB] })
  expect(await screen.findByRole("heading", { name: "Dos seus times" })).toBeTruthy()
  expect(screen.getByText("Time Web")).toBeTruthy()
  expect(screen.getByRole("button", { name: "Mais ações de blueprint Meu" })).toBeTruthy()
  // Quem não pode apagar vê só o Duplicar.
  expect(screen.queryByRole("button", { name: "Mais ações de blueprint Do time" })).toBeNull()
  expect(screen.getByRole("button", { name: "Duplicar blueprint Do time" })).toBeTruthy()
})

it("não diz que um agente preparou o blueprint que perdeu o time", async () => {
  api.listBlueprints.mockResolvedValue([bp({ id: "bp-s", name: "Sem time", source: "snapshot", private: true })])
  renderWithQuery(<BlueprintsSection />)
  const mine = (await screen.findByRole("heading", { name: "Só seus" })).closest("section, div")!
  expect(mine.parentElement).toHaveTextContent("Sem time")
  expect(screen.getByText(/Ao terminar uma tarefa, o agente pode guardar/)).toBeTruthy()
  await rowAction("blueprint Sem time", "Apagar")
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Apagar" }))
  await waitFor(() => expect(api.deleteBlueprint).toHaveBeenCalledWith("bp-s"))
})

const none = { critical: 0, high: 0, medium: 0, low: 0, fixable: 0 }
const checked = (p: Partial<ImageCheck> = {}): ImageCheck => ({
  status: "scanned",
  own: none,
  base: none,
  excepted: none,
  blocking: 0,
  digest: "sha256:abc",
  ...p,
})
const withLatest = (p: Partial<BlueprintVersion>, d: Partial<BlueprintDetail> = {}) => {
  const [latest, old] = detail().versions
  return detail({
    versions: [
      { ...latest, ...p },
      { ...old, status: "ready", imageCheck: checked() },
    ],
    ...d,
  })
}

it("diz que a versão foi impedida, qual segue valendo, e abre as falhas dela", async () => {
  const blocked = checked({ own: { ...none, critical: 1 }, blocking: 1, blockedReason: "1 falha com correção." })
  api.listImageFindings.mockResolvedValue([])
  api.getBlueprint.mockResolvedValue(withLatest({ status: "blocked", imageCheck: blocked }, { version: 1 }))
  renderWithQuery(<BlueprintsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Abrir blueprint API" }))
  const alert = within(await screen.findByRole("alert"))
  expect(alert.getByText("A versão 2 foi impedida. A versão 1 continua valendo.")).toBeTruthy()
  expect(screen.getByText("impedida")).toBeTruthy()
  expect(screen.getByText("Nenhuma falha a impedir.")).toBeTruthy()
  await userEvent.click(alert.getByRole("button", { name: "Ver falhas" }))
  expect(await screen.findByRole("heading", { name: "Verificação da versão 2" })).toHaveFocus()
  expect(api.listImageFindings).toHaveBeenCalledWith("bp-api", 2)
  await userEvent.click(screen.getByRole("button", { name: "Fechar a verificação da versão 2" }))
  expect(screen.getByRole("button", { name: "Ver a verificação da versão 2" })).toHaveFocus()
})

it("espera a verificação para salvar de novo", async () => {
  api.getBlueprint.mockResolvedValue(withLatest({ status: "scanning" }, { version: 1 }))
  renderWithQuery(<BlueprintsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Abrir blueprint API" }))
  expect(await screen.findByText(/Verificando a imagem da versão 2/)).toBeTruthy()
  expect(screen.getByText("verificando")).toBeTruthy()
  await userEvent.type(screen.getByLabelText("devcontainer.json"), " ")
  expect(screen.getByRole("button", { name: "Salvar versão" })).toBeDisabled()
})

it("mostra a verificação do original, impedido depois de estar em uso", async () => {
  const imageCheck = checked({ platform: true, status: "unverified", reason: "sem a base", blockedReason: "Espere." })
  api.listImageFindings.mockResolvedValue([])
  api.listBlueprints.mockResolvedValue([bp({ blocked: "A imagem deste blueprint foi impedida." })])
  api.getBlueprint.mockResolvedValue(detail({ version: undefined, versions: [], imageCheck }))
  renderWithQuery(<BlueprintsSection />)
  expect(await screen.findByText("A imagem deste blueprint foi impedida.")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Abrir blueprint Linux + Claude" }))
  expect(await screen.findByText(/A imagem em vigor foi impedida/)).toBeTruthy()
  await userEvent.click(within(screen.getByRole("alert")).getByRole("button", { name: "Ver falhas" }))
  expect(await screen.findByRole("heading", { name: "Verificação da imagem em vigor" })).toBeTruthy()
  // A imagem da plataforma não é deste blueprint: não há o que verificar nem aceitar aqui.
  expect(screen.queryByRole("button", { name: "Verificar de novo" })).toBeNull()
})

it("pede confirmação ao sair com a rede mudada e não salva", async () => {
  const user = userEvent.setup()
  renderWithQuery(<BlueprintsSection />)
  await user.click(await screen.findByRole("button", { name: "Abrir blueprint API" }))
  await user.click(await screen.findByRole("radio", { name: "Só estes destinos" }))
  await user.click(screen.getByRole("button", { name: "Blueprints" }))
  expect(await screen.findByText("Descartar as alterações?")).toBeTruthy()
})
