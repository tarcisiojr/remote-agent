import { screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Access, Directory } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { DirectoryBlock } from "./directory-block"

const { api, toast } = vi.hoisted(() => ({
  api: { getDirectory: vi.fn(), setDirectory: vi.fn(), createDirectoryToken: vi.fn(), revokeDirectoryToken: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api, SSO_PROVIDER: "sso" }))
vi.mock("sonner", () => ({ toast }))

const access = (over: Partial<Access> = {}): Access => ({
  local: true,
  localRequired: false,
  sso: true,
  callbackUrl: "",
  providers: [],
  people: [],
  ...over,
})
let saved: Directory

beforeEach(() => {
  vi.clearAllMocks()
  saved = {
    provider: "sso",
    url: "https://agents.example.com/api/scim/v2",
    enabled: true,
    claim: "sub",
    maxBlocksPerHour: 10,
    tokens: [{ id: "sct-1", hint: "9f3a", createdAt: "2026-12-01T12:00:00Z" }],
    total: 24,
    off: 1,
    lastChangeAt: "2026-12-20T12:00:00Z",
    attention: [],
    pending: {},
  }
  api.getDirectory.mockImplementation(async () => saved)
  api.setDirectory.mockImplementation(async (_: string, req: object) => (saved = { ...saved, ...req }))
  api.createDirectoryToken.mockImplementation(async (_: string, days: number) => {
    const token = { id: "sct-2", hint: "beef", createdAt: "2026-12-21T12:00:00Z" }
    saved = { ...saved, tokens: [token, ...saved.tokens] }
    return { ...token, secret: `rsc_segredo${days}` }
  })
  api.revokeDirectoryToken.mockImplementation(async (_: string, id: string) => {
    saved = { ...saved, tokens: saved.tokens.filter((t) => t.id !== id) }
  })
})

it("sem provedor, diz o que falta", () => {
  renderWithQuery(<DirectoryBlock access={access({ sso: false })} />)
  expect(screen.getByText(/Adicione um provedor de login/)).toBeInTheDocument()
})

it("liga, escolhe o campo e recusa um freio que não é número", async () => {
  saved = { ...saved, enabled: false, tokens: [], total: 0, off: 0, lastChangeAt: undefined }
  renderWithQuery(<DirectoryBlock access={access()} />)
  expect(await screen.findByText("Desligado")).toBeInTheDocument()
  expect(screen.queryByRole("button", { name: "Criar token" })).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Editar o SCIM de SSO da instalação" }))
  const form = screen.getByRole("form", { name: "SCIM de SSO da instalação" })
  const on = within(form).getByRole("switch", { name: "Receber as contas deste provedor" })
  expect(on).toHaveFocus()
  await userEvent.click(on)
  const claim = within(form).getByRole("textbox", { name: "Campo do token de login" })
  await userEvent.clear(claim)
  await userEvent.type(claim, " oid ")
  const brake = within(form).getByRole("spinbutton", { name: "Desligamentos por hora" })
  await userEvent.clear(brake)
  expect(within(form).getByRole("button", { name: "Salvar" })).toBeDisabled()
  await userEvent.type(brake, "25{Enter}")
  expect(api.setDirectory).toHaveBeenCalledWith("sso", { enabled: true, claim: "oid", maxBlocksPerHour: 25 })
  expect(await screen.findByText("Ligado. O provedor ainda não mandou ninguém.")).toBeInTheDocument()
  expect(screen.getByRole("button", { name: "Criar token" })).toBeInTheDocument()
})

it("mostra o token uma vez, e na troca os dois até um ser revogado", async () => {
  renderWithQuery(<DirectoryBlock access={access()} />)
  expect(await screen.findByText(/^24 pessoas, 1 desligada · último aviso em/)).toBeInTheDocument()
  await userEvent.click(screen.getByRole("combobox", { name: /Validade do token/ }))
  await userEvent.click(await screen.findByRole("option", { name: "90 dias" }))
  await userEvent.click(screen.getByRole("button", { name: "Criar outro token" }))
  expect(await screen.findByText("rsc_segredo90")).toBeInTheDocument()
  expect(await screen.findByText(/O anterior ainda vale por até 7 dias/)).toBeInTheDocument()
  expect(screen.queryByRole("button", { name: "Criar outro token" })).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: "Já copiei" }))
  expect(screen.queryByText("rsc_segredo90")).toBeNull()
  await userEvent.click(screen.getByRole("button", { name: /termina em 9f3a/ }))
  await userEvent.click(await screen.findByRole("button", { name: "Revogar" }))
  expect(api.revokeDirectoryToken).toHaveBeenCalledWith("sso", "sct-1")
  expect(await screen.findByRole("button", { name: "Criar outro token" })).toBeInTheDocument()
})

it("diz quem pede atenção, a última recusa e o que fazer", async () => {
  saved = {
    ...saved,
    problem: "o freio segurou o desligamento de davi@example.com",
    problemAt: "2026-12-20T12:00:00Z",
    attention: [
      { problem: "waiting", name: "elisa@example.com", email: "elisa@example.com" },
      { problem: "other_account", name: "Caio", email: "caio@example.com" },
    ],
    pending: { waiting: 60, other_account: 1 },
  }
  renderWithQuery(<DirectoryBlock access={access()} />)
  expect(await screen.findByText(/o freio segurou o desligamento de davi/)).toBeInTheDocument()
  const [other, waiting] = screen.getAllByRole("group").filter((g) => g.tagName === "DETAILS")
  expect(other).toHaveTextContent("Outra conta ainda ativa1")
  expect(other).toHaveTextContent("Caio · caio@example.com")
  expect(waiting).toHaveTextContent("E mais 59.")
})

it("parado por outro endereço, explica antes de apagar o que veio do anterior", async () => {
  saved = { ...saved, stopped: "moved" }
  renderWithQuery(<DirectoryBlock access={access()} />)
  expect(await screen.findByText(/apaga as pessoas e os tokens do anterior/)).toBeInTheDocument()
  expect(screen.queryByText("Endereço")).toBeNull()
})

it("a falha ao ler deixa tentar de novo", async () => {
  api.getDirectory.mockRejectedValueOnce(new Error("fora do ar"))
  renderWithQuery(<DirectoryBlock access={access()} />)
  await userEvent.click(await screen.findByRole("button", { name: /Tentar/ }))
  expect(await screen.findByText("SSO da instalação")).toBeInTheDocument()
})
