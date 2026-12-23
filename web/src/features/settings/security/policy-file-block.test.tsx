import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { ApiError, type PolicyComparison } from "@/lib/api/types"
import { renderWithQuery } from "@/test/render"
import { PolicyFileBlock } from "./policy-file-block"

const { api, toast } = vi.hoisted(() => ({
  api: { comparePolicy: vi.fn(), applyPolicy: vi.fn(), exportPolicy: vi.fn() },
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
  same: 1,
}

beforeEach(() => {
  vi.clearAllMocks()
  api.comparePolicy.mockResolvedValue(MIXED)
  api.applyPolicy.mockResolvedValue(MIXED)
})

const press = async (name: string | RegExp) => userEvent.click(await screen.findByRole("button", { name }))

it("mostra o que abre antes do que fecha, com o efeito, e só então aplica", async () => {
  renderWithQuery(<PolicyFileBlock />)
  await press("Comparar com o Restrito")
  const title = await screen.findByRole("heading", { name: "Restrito: 3 regras para mudar" })
  expect(document.activeElement).toBe(title)
  expect(screen.getAllByRole("heading", { level: 5 }).map((h) => h.textContent)).toEqual([
    "Ficam mais abertas (1)",
    "Ficam mais fechadas (1)",
    "Mudam, sem abrir nem fechar (1)",
  ])
  const docker = within(screen.getByText("Docker").closest("li")!)
  expect(docker.getByText(/As sandboxes que já o têm continuam/)).toBeTruthy()
  expect(screen.getByText("1 regra já com o mesmo valor.")).toBeTruthy()
  await press(/Ficam como estão: 1 regra/)
  expect(await screen.findByText("release/*")).toBeTruthy()
  await press("O que isto não cobre")
  expect(await screen.findByText(/destinos de rede, repositórios liberados/)).toBeTruthy()
  expect(api.applyPolicy).not.toHaveBeenCalled()

  await press("Aplicar e abrir 1 regra")
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("3 regras mudaram"))
  expect(api.applyPolicy).toHaveBeenCalledWith({ profile: "restricted" }, "r1")
  expect(screen.queryByRole("heading", { level: 4 })).toBeNull()
  expect(document.activeElement).toBe(screen.getByRole("button", { name: "Comparar com o Restrito" }))
})

it("se as regras mudaram, não aplica, e compara de novo", async () => {
  api.applyPolicy.mockRejectedValueOnce(new ApiError(409, "conflict", "mudaram"))
  renderWithQuery(<PolicyFileBlock />)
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

it("outra falha ao aplicar diz que nada mudou, e a comparação fica", async () => {
  api.applyPolicy.mockRejectedValueOnce(new Error("fora do ar"))
  renderWithQuery(<PolicyFileBlock />)
  await press("Comparar com o Restrito")
  await press("Aplicar e abrir 1 regra")
  await waitFor(() => expect(toast.error).toHaveBeenCalledWith("Nenhuma regra mudou", { description: "fora do ar" }))
  await press("Cancelar")
  expect(screen.queryByRole("heading", { level: 4 })).toBeNull()
})

it("o arquivo vai como a pessoa o escreveu, e o grande demais nem é enviado", async () => {
  api.comparePolicy.mockResolvedValue({ revision: "r1", changes: [], kept: [], same: 41 })
  renderWithQuery(<PolicyFileBlock />)
  const input = screen.getByLabelText("Arquivo de política")
  await userEvent.click(screen.getByRole("button", { name: "Comparar um arquivo" }))
  await userEvent.upload(input, new File(['{"a":1,"a":2}'], "acme.json", { type: "application/json" }))
  expect(await screen.findByRole("heading", { name: "acme.json: nada muda" })).toBeTruthy()
  expect(api.comparePolicy).toHaveBeenCalledWith({ file: '{"a":1,"a":2}' })
  expect(screen.queryByRole("button", { name: /Aplicar/ })).toBeNull()
  await press("Fechar")

  await userEvent.upload(input, new File(["x".repeat(65 * 1024)], "g.json", { type: "application/json" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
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
  renderWithQuery(<PolicyFileBlock />)
  await press("Exportar")
  await waitFor(() => expect(names).toEqual(["politica-de-seguranca.json"]))
  expect(url.mock.calls[0][0].type).toBe("application/json")
  click.mockRestore()
})
