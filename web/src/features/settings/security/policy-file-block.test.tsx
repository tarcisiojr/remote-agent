import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type PolicyComparison } from "@/lib/api/types"
import { renderWithQuery } from "@/test/render"
import { PolicyFileBlock } from "./policy-file-block"

const { api, toast } = vi.hoisted(() => ({
  api: {
    comparePolicy: vi.fn(),
    applyPolicy: vi.fn(),
    exportPolicy: vi.fn(),
    countDockerSandboxes: vi.fn(),
    countWebEditors: vi.fn(),
  },
  toast: { error: vi.fn(), success: vi.fn() },
}))
vi.mock("@/lib/api", async () => ({ ...(await import("@/lib/api/types")), api }))
vi.mock("sonner", () => ({ toast }))

const MIXED: PolicyComparison = {
  revision: "r1",
  changes: [
    { rule: "sandbox.docker", from: true, to: false, direction: "tightened" },
    { rule: "review.forkLogin", from: false, to: true, direction: "loosened" },
    { rule: "authorship.label", from: "agente", to: "", direction: "changed" },
  ],
  kept: [{ rule: "git.protected", value: ["release/*"] }],
  stricter: [{ rule: "login.idleSeconds", value: 900 }],
  same: 1,
  blockedBlueprints: 0,
  needsOwnFactor: false,
}

beforeEach(() => {
  vi.clearAllMocks()
  api.comparePolicy.mockResolvedValue(MIXED)
  api.applyPolicy.mockResolvedValue(MIXED)
  api.countDockerSandboxes.mockResolvedValue(3)
  api.countWebEditors.mockResolvedValue({ editors: 2 })
})

const press = async (name: string | RegExp) => userEvent.click(await screen.findByRole("button", { name }))

it("mostra o que abre antes do que fecha, com o efeito, e só então aplica", async () => {
  renderWithQuery(<PolicyFileBlock onOpen={vi.fn()} />)
  await press("Comparar com o Restrito")
  const title = await screen.findByRole("heading", { name: "Restrito: 3 regras para mudar" })
  expect(document.activeElement).toBe(title)
  expect(screen.getAllByRole("heading", { level: 5 }).map((h) => h.textContent)).toEqual([
    "Ficam mais abertas (1)",
    "Ficam mais fechadas (1)",
    "Mudam, sem um lado claro (1)",
  ])
  const docker = within(screen.getByText("Docker").closest("li")!)
  expect(docker.getByText(/As novas de blueprints que o usam são recusadas, também por gatilho/)).toBeTruthy()
  expect(await docker.findByText("3 sandboxes de antes continuam com Docker.")).toBeTruthy()
  // O risco é o mesmo que a outra tela pede para confirmar.
  expect(screen.getByText(/Quem escreveu esse código pode fazer o agente copiá-los/)).toBeTruthy()
  expect(within(screen.getByText("Label dos MRs do agente").closest("li")!).getByText(/próximos MRs/)).toBeTruthy()
  expect(screen.getByText("1 regra já com o mesmo valor.")).toBeTruthy()
  await press("Ficam como estão: 1 regra, sem valor no Restrito")
  expect(await screen.findByText("release/*")).toBeTruthy()
  await press("Ficam como estão: 1 regra, já mais fechada que no Restrito")
  expect(await screen.findByText("Até 15 minutos")).toBeTruthy()
  await press("O que isto não cobre")
  expect(await screen.findByText(/destinos de rede, repositórios liberados/)).toBeTruthy()
  expect(screen.getByText(/menos na identificação do agente no git/)).toBeTruthy()
  expect(api.applyPolicy).not.toHaveBeenCalled()

  await press("Aplicar e abrir 1 regra")
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("3 regras mudaram"))
  expect(api.applyPolicy).toHaveBeenCalledWith({ profile: "restricted" }, "r1")
  expect(screen.queryByRole("heading", { level: 4 })).toBeNull()
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Comparar com o Restrito" }))
})

it("se as regras mudaram, não aplica, e compara de novo", async () => {
  api.applyPolicy.mockRejectedValueOnce(new ApiError(409, "conflict", "mudaram"))
  renderWithQuery(<PolicyFileBlock onOpen={vi.fn()} />)
  await press("Comparar com o Restrito")
  await press("Aplicar e abrir 1 regra")
  expect(await screen.findByText("As regras mudaram depois desta comparação")).toBeTruthy()
  expect(screen.queryByRole("button", { name: /Aplicar/ })).toBeNull()
  expect(toast.error).not.toHaveBeenCalled()

  api.comparePolicy.mockResolvedValue({ ...MIXED, revision: "r2", changes: [MIXED.changes[0]] })
  await press("Comparar de novo")
  await press("Aplicar em 1 regra")
  expect(api.applyPolicy).toHaveBeenLastCalledWith({ profile: "restricted" }, "r2")
  await waitFor(() => expect(toast.success).toHaveBeenCalled())
})

it.each([
  ["a rede caiu", new ApiError(0, "network", "sem conexão")],
  ["o servidor falhou", new ApiError(502, "bad_gateway", "fora do ar")],
  ["o corpo veio cortado", new SyntaxError("fim inesperado")],
])("se %s, não diz que nada mudou, e pede para comparar de novo", async (_, error) => {
  api.applyPolicy.mockRejectedValueOnce(error)
  renderWithQuery(<PolicyFileBlock onOpen={vi.fn()} />)
  await press("Comparar com o Restrito")
  await press("Aplicar e abrir 1 regra")
  expect(await screen.findByText("Não foi possível confirmar se as regras mudaram")).toBeTruthy()
  expect(toast.error).not.toHaveBeenCalled()
  expect(screen.queryByRole("button", { name: /Aplicar/ })).toBeNull()

  api.comparePolicy.mockResolvedValue({ ...MIXED, changes: [], same: 4 })
  await press("Comparar de novo")
  expect(await screen.findByRole("heading", { name: "Restrito: nada muda" })).toBeTruthy()
})

it("diz quantos blueprints a regra nova impede, uma vez só, e quando não contou o Docker", async () => {
  api.countDockerSandboxes.mockRejectedValue(new Error("fora do ar"))
  const images: PolicyComparison["changes"] = [
    { rule: "blueprints.blockFrom", from: "never", to: "medium", direction: "tightened" },
    { rule: "sandbox.webEditor", from: true, to: false, direction: "tightened" },
    { rule: "blueprints.unverified", from: false, to: true, direction: "tightened" },
  ]
  api.comparePolicy.mockResolvedValue({ ...MIXED, changes: [MIXED.changes[0], ...images], blockedBlueprints: 2 })
  renderWithQuery(<PolicyFileBlock onOpen={vi.fn()} />)
  await press("Comparar com o Restrito")
  expect(await screen.findAllByText(/^2 blueprints em uso deixam de abrir sandboxes novas/)).toHaveLength(1)
  expect(await screen.findByText("Não foi possível contar as sandboxes com Docker.")).toBeTruthy()
  expect(await screen.findByText("2 editores abertos agora.")).toBeTruthy()

  api.comparePolicy.mockResolvedValue({ ...MIXED, changes: images, blockedBlueprints: 1 })
  await press("Comparar com o Restrito")
  expect(await screen.findByText(/^1 blueprint em uso deixa de abrir/)).toBeTruthy()
})

it("a recusa do control plane diz que nada mudou, e a comparação fica", async () => {
  api.applyPolicy.mockRejectedValueOnce(new ApiError(403, "forbidden", "sem permissão"))
  renderWithQuery(<PolicyFileBlock onOpen={vi.fn()} />)
  await press("Comparar com o Restrito")
  await press("Aplicar e abrir 1 regra")
  await waitFor(() => expect(toast.error).toHaveBeenCalledWith("Nenhuma regra mudou", { description: "sem permissão" }))
  await press("Cancelar")
  expect(screen.queryByRole("heading", { level: 4 })).toBeNull()
})

it("o arquivo vai como a pessoa o escreveu, e o grande demais nem é enviado", async () => {
  api.comparePolicy.mockResolvedValue({
    revision: "r1",
    changes: [],
    kept: [],
    stricter: [],
    same: 41,
    blockedBlueprints: 0,
    needsOwnFactor: false,
  })
  renderWithQuery(<PolicyFileBlock onOpen={vi.fn()} />)
  const input = screen.getByLabelText("Arquivo de política")
  await userEvent.click(screen.getByRole("button", { name: "Comparar um arquivo" }))
  await userEvent.upload(input, new File(['{"a":1,"a":2}'], "acme.json", { type: "application/json" }))
  expect(await screen.findByRole("heading", { name: "acme.json: nada muda" })).toBeTruthy()
  expect(api.comparePolicy).toHaveBeenCalledWith({ file: '{"a":1,"a":2}' })
  expect(screen.queryByRole("button", { name: /Aplicar/ })).toBeNull()
  await press("Fechar")

  await userEvent.upload(input, new File(["x".repeat(65 * 1024)], "g.json", { type: "application/json" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  // "são" em Latin-1: trocado por outro caractere, o branch protegido seria outro.
  await userEvent.upload(input, new File([new Uint8Array([0x73, 0xe3, 0x6f])], "l.json", { type: "application/json" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenLastCalledWith("Não foi possível comparar", {
      description: expect.stringContaining("não está em UTF-8"),
    })
  )
  expect(api.comparePolicy).toHaveBeenCalledTimes(1)
})

it("exporta as regras num arquivo legível", async () => {
  api.exportPolicy.mockResolvedValue({ format: "remote-agents/policy", version: 1, scope: "organization", rules: {} })
  const url = vi.fn<(blob: Blob) => string>(() => "blob:politica")
  URL.createObjectURL = url as unknown as typeof URL.createObjectURL
  URL.revokeObjectURL = vi.fn()
  const names: string[] = []
  const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    names.push(this.download)
  })
  renderWithQuery(<PolicyFileBlock onOpen={vi.fn()} />)
  await press("Exportar")
  await waitFor(() => expect(names).toEqual(["politica-de-seguranca.json"]))
  expect(url.mock.calls[0][0].type).toBe("application/json")
  click.mockRestore()
})

it("sem o segundo fator de quem aplica, diz isso já na comparação e leva a ligá-lo", async () => {
  api.comparePolicy.mockResolvedValue({ ...MIXED, needsOwnFactor: true })
  const onOpen = vi.fn()
  renderWithQuery(<PolicyFileBlock onOpen={onOpen} />)
  await press("Comparar com o Restrito")
  expect(await screen.findByText("Ligue antes o seu segundo fator")).toBeTruthy()
  expect(screen.queryByRole("button", { name: /Aplicar/ })).toBeNull()
  await press("Ligar o segundo fator")
  expect(onOpen).toHaveBeenCalledWith("password")

  api.comparePolicy.mockResolvedValue(MIXED)
  await press("Comparar de novo")
  expect(await screen.findByRole("button", { name: "Aplicar e abrir 1 regra" })).toBeTruthy()
})

it("a recusa por falta do segundo fator não diz que as regras mudaram", async () => {
  api.applyPolicy.mockRejectedValueOnce(new ApiError(409, "second_factor_needed", "ligue antes"))
  renderWithQuery(<PolicyFileBlock onOpen={vi.fn()} />)
  await press("Comparar com o Restrito")
  await press("Aplicar e abrir 1 regra")
  expect(await screen.findByText("Ligue antes o seu segundo fator")).toBeTruthy()
  expect(screen.queryByText("As regras mudaram depois desta comparação")).toBeNull()
})
