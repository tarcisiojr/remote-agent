import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { ImageCheck, ImageException, ImageFinding, ImageSecurity } from "@/lib/api"
import { ADMIN_CAN, renderWithQuery } from "@/test/render"
import { ExceptionsBlock } from "./exceptions-block"
import { ImageFindings } from "./image-findings"
import { ImageStatus } from "./image-status"

const { api, toast } = vi.hoisted(() => ({
  api: {
    listImageFindings: vi.fn(),
    scanBlueprint: vi.fn(),
    listImageExceptions: vi.fn(),
    createImageException: vi.fn(),
    revokeImageException: vi.fn(),
    getImageSecurity: vi.fn(),
    rotateSigningKey: vi.fn(),
    listBlueprints: vi.fn(),
    listAgents: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const admin = { can: ADMIN_CAN }
const none = { critical: 0, high: 0, medium: 0, low: 0, fixable: 0 }
const check = (p: Partial<ImageCheck> = {}): ImageCheck => ({
  status: "scanned",
  own: none,
  base: none,
  excepted: none,
  blocking: 0,
  digest: "sha256:abc",
  signedAt: "2026-12-12T12:00:00Z",
  ...p,
})
const finding = (p: Partial<ImageFinding> = {}): ImageFinding => ({
  key: `${p.id ?? "CVE-2099-0002"}|${p.package ?? "lodash"}`,
  id: "CVE-2099-0002",
  package: "lodash",
  version: "4.17.4",
  fixed: "4.17.12",
  severity: "CRITICAL",
  group: "own",
  blocking: true,
  ...p,
})
const exception = (p: Partial<ImageException> = {}): ImageException => ({
  id: "exc-1",
  scope: "blueprint",
  targetId: "bp-api",
  kind: "vulnerability",
  vulnId: "CVE-2099-0002",
  package: "lodash",
  reason: "Só roda no build.",
  author: "Ana",
  createdAt: "2026-12-01T12:00:00Z",
  expiresAt: "2099-01-01T12:00:00Z",
  ...p,
})
const security = (p: Partial<ImageSecurity> = {}): ImageSecurity => ({
  signingKey: "SHA256:chave",
  scanner: true,
  dbAt: "2026-12-11T12:00:00Z",
  base: check({ base: { ...none, high: 3 } }),
  ...p,
})

beforeEach(() => {
  vi.clearAllMocks()
  api.listImageFindings.mockResolvedValue([finding()])
  api.listImageExceptions.mockResolvedValue([])
  api.listBlueprints.mockResolvedValue([{ id: "bp-api", name: "API" }])
  api.listAgents.mockResolvedValue([
    { id: "claude", name: "Claude Code", custom: false },
    { id: "acme", name: "Acme", custom: true, install: "RUN acme" },
  ])
  api.getImageSecurity.mockResolvedValue(security())
  api.createImageException.mockResolvedValue(exception())
  api.scanBlueprint.mockResolvedValue(undefined)
  api.revokeImageException.mockResolvedValue(undefined)
  api.rotateSigningKey.mockResolvedValue({ key: "SHA256:nova", refused: 0 })
})

const openFindings = (me = {}, c = check(), canScan = true) =>
  renderWithQuery(<ImageFindings id="f" blueprintId="bp-api" version={7} check={c} canScan={canScan} />, me)

it("separa o que a versão trouxe do que já vinha na base, e o que impede", async () => {
  api.listImageFindings.mockResolvedValue([
    finding(),
    finding({ id: "TEMP-1", package: "tar", fixed: undefined, severity: "LOW", blocking: false }),
    finding({ id: "CVE-2099-0003", package: "qs", blocking: false, blocksAt: "2026-12-29T12:00:00Z" }),
    finding({ id: "CVE-2099-0004", package: "libc6", group: "base", blocking: false }),
    finding({ id: "CVE-2099-0005", package: "axios", group: "excepted", blocking: false }),
  ])
  openFindings(admin)
  expect(screen.getByRole("heading", { name: "Verificação da versão 7" })).toHaveFocus()
  expect(await screen.findByRole("heading", { name: "Desta versão (3)" })).toBeTruthy()
  expect(screen.getByRole("heading", { name: "Da imagem base (1)" })).toBeTruthy()
  expect(screen.getByRole("heading", { name: "Com exceção (1)" })).toBeTruthy()
  expect(screen.getAllByText("Impede")).toHaveLength(1)
  expect(screen.getByText("Impede a partir de 29/12/2026")).toBeTruthy()
  expect(screen.getByRole("link", { name: "CVE-2099-0002" })).toHaveAttribute("rel", "noreferrer")
  expect(screen.queryByRole("link", { name: "TEMP-1" })).toBeNull()
  expect(screen.getByText(/sem correção ainda/)).toBeTruthy()
  // Só se aceita o que a versão trouxe: o resto já não impede.
  expect(screen.getAllByRole("button", { name: /^Aceitar/ })).toHaveLength(3)
  expect(screen.getByText(/assinado por esta instalação em 12\/12\/2026/)).toBeTruthy()
})

it("aceita uma falha com motivo e prazo, e o foco não se perde", async () => {
  openFindings(admin)
  await userEvent.click(await screen.findByRole("button", { name: "Aceitar CVE-2099-0002 em lodash" }))
  const form = within(screen.getByRole("form", { name: "Exceção para CVE-2099-0002 em lodash" }))
  const reason = form.getByLabelText("Por que aceitar")
  expect(reason).toHaveFocus()
  await userEvent.type(reason, "curto{Escape}")
  await waitFor(() => expect(screen.getByRole("button", { name: /^Aceitar CVE/ })).toHaveFocus())

  await userEvent.click(screen.getByRole("button", { name: /^Aceitar CVE/ }))
  const submit = screen.getByRole("button", { name: "Registrar exceção" })
  await userEvent.type(screen.getByLabelText("Por que aceitar"), "  Só roda no build.  ")
  expect(submit).toBeEnabled()
  const days = screen.getByLabelText("Por quantos dias")
  await userEvent.clear(days)
  await userEvent.type(days, "91")
  expect(submit).toBeDisabled()
  expect(screen.getByText("De 1 a 90.")).toBeTruthy()
  await userEvent.clear(days)
  await userEvent.type(days, "10")
  await userEvent.click(screen.getByLabelText("Onde vale"))
  await userEvent.click(await screen.findByRole("option", { name: "Em todas as imagens" }))

  api.createImageException.mockRejectedValueOnce(new Error("caiu"))
  await userEvent.click(submit)
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível registrar a exceção", { description: "caiu" })
  )
  expect(screen.getByLabelText("Por que aceitar")).toHaveValue("  Só roda no build.  ")
  await userEvent.click(submit)
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Exceção registrada até 01/01/2099"))
  expect(api.createImageException).toHaveBeenLastCalledWith({
    scope: "organization",
    targetId: undefined,
    kind: "vulnerability",
    vulnId: "CVE-2099-0002",
    package: "lodash",
    reason: "Só roda no build.",
    days: 10,
  })
  await waitFor(() => expect(screen.getByRole("heading", { name: "Verificação da versão 7" })).toHaveFocus())
})

it("quem não administra vê as falhas, mas não aceita nem verifica", async () => {
  openFindings({}, check(), false)
  expect(await screen.findByText("Impede")).toBeTruthy()
  expect(screen.queryByRole("button")).toBeNull()
})

it("a imagem sem resultado é aceita só neste blueprint", async () => {
  api.listImageFindings.mockResolvedValue([])
  openFindings(admin, check({ status: "unverified", reason: "sem a base" }))
  expect(await screen.findByText(/não dá para dizer que falhas ela tem/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Aceitar sem verificação" }))
  expect(screen.queryByLabelText("Onde vale")).toBeNull()
  await userEvent.type(screen.getByLabelText("Por que aceitar"), "Instalação sem internet.")
  await userEvent.click(screen.getByRole("button", { name: "Registrar exceção" }))
  await waitFor(() =>
    expect(api.createImageException).toHaveBeenCalledWith(
      expect.objectContaining({ scope: "blueprint", targetId: "bp-api", kind: "unverified", days: 30 })
    )
  )
})

it("sem cofre, diz que não há assinatura, sem tratar a imagem como recusada", async () => {
  openFindings({}, check({ signedAt: undefined, signatureNote: "esta instalação não tem cofre" }))
  expect(await screen.findByText(/Sem assinatura conferida: esta instalação não tem cofre\./)).toBeTruthy()
})

it("verifica de novo, e diz quando não dá", async () => {
  api.listImageFindings.mockResolvedValue([])
  openFindings()
  expect(await screen.findByText(/não achou nenhuma falha conhecida/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Verificar de novo" }))
  await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Verificação pedida", expect.anything()))
  expect(api.scanBlueprint).toHaveBeenCalledWith("bp-api", 7)
  api.scanBlueprint.mockRejectedValue(new Error("espere"))
  await userEvent.click(screen.getByRole("button", { name: "Verificar de novo" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível pedir a verificação", { description: "espere" })
  )
})

it("começa pelas piores, e mostra todas a pedido", async () => {
  api.listImageFindings.mockResolvedValue(
    Array.from({ length: 12 }, (_, i) => finding({ id: `CVE-2099-10${i + 10}`, package: `p${i}` }))
  )
  openFindings()
  expect(await screen.findAllByRole("listitem")).toHaveLength(10)
  await userEvent.click(screen.getByRole("button", { name: "Mostrar as 12 falhas: Desta versão" }))
  expect(screen.getAllByRole("listitem")).toHaveLength(12)
})

it("lista as exceções em vigor e encerra uma depois de confirmar", async () => {
  api.listImageExceptions.mockResolvedValue([
    exception(),
    exception({ id: "exc-2", kind: "unverified", scope: "agent", targetId: "acme" }),
    exception({ id: "exc-3", scope: "organization", targetId: undefined, vulnId: "CVE-2099-0009" }),
    exception({ id: "exc-4", expiresAt: "2020-01-01T00:00:00Z" }),
  ])
  renderWithQuery(<ExceptionsBlock />, admin)
  expect(await screen.findByText(/No blueprint API. Aceita por Ana, vence em 01\/01\/2099/)).toBeTruthy()
  expect(screen.getByText(/No agente Acme/)).toBeTruthy()
  expect(screen.getByText(/Em todas as imagens/)).toBeTruthy()
  expect(screen.getByText(/1 já venceu ou foi encerrada/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Encerrar a exceção: CVE-2099-0002 em lodash" }))
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Encerrar" }))
  await waitFor(() => expect(api.revokeImageException).toHaveBeenCalledWith("exc-1"))
})

it("aceita a falha de um agente, copiada da recusa, ou a imagem dele sem verificação", async () => {
  renderWithQuery(<ExceptionsBlock />, admin)
  await userEvent.click(await screen.findByRole("button", { name: "Aceitar para um agente" }))
  const agent = screen.getByLabelText("Agente")
  expect(agent).toHaveFocus()
  expect(agent).toHaveTextContent("Acme")
  await userEvent.type(screen.getByLabelText("Por que aceitar"), "Só roda na instalação.")
  const submit = screen.getByRole("button", { name: "Registrar exceção" })
  expect(submit).toBeDisabled()
  await userEvent.type(screen.getByLabelText("Falha"), " CVE-2099-0002 ")
  await userEvent.type(screen.getByLabelText("Pacote"), "lodash")
  // Sem quadros: o foco que dependesse de um não chegaria, como na máquina carregada.
  vi.stubGlobal("requestAnimationFrame", () => 0)
  await userEvent.click(submit)
  await waitFor(() =>
    expect(api.createImageException).toHaveBeenCalledWith({
      scope: "agent",
      targetId: "acme",
      kind: "vulnerability",
      vulnId: "CVE-2099-0002",
      package: "lodash",
      reason: "Só roda na instalação.",
      days: 30,
    })
  )
  await waitFor(() => expect(screen.getByRole("button", { name: "Aceitar para um agente" })).toHaveFocus())
  vi.unstubAllGlobals()

  await userEvent.click(screen.getByRole("button", { name: "Aceitar para um agente" }))
  await userEvent.click(screen.getByLabelText("O que aceitar"))
  await userEvent.click(await screen.findByRole("option", { name: "A imagem não verificada" }))
  expect(screen.queryByLabelText("Falha")).toBeNull()
  await userEvent.type(screen.getByLabelText("Por que aceitar"), "Instalação sem internet.")
  await userEvent.click(screen.getByRole("button", { name: "Registrar exceção" }))
  await waitFor(() =>
    expect(api.createImageException).toHaveBeenLastCalledWith(
      expect.objectContaining({ scope: "agent", targetId: "acme", kind: "unverified", vulnId: undefined })
    )
  )
})

it("não oferece a exceção de agente a quem não administra", async () => {
  renderWithQuery(<ExceptionsBlock />)
  expect(await screen.findByText("Nenhuma em vigor.")).toBeTruthy()
  expect(screen.queryByRole("button")).toBeNull()
})

it("sem exceções, ensina onde registrar só quem pode", async () => {
  const { unmount } = renderWithQuery(<ExceptionsBlock />, admin)
  expect(await screen.findByText(/abra o blueprint, veja as falhas/)).toBeTruthy()
  unmount()
  renderWithQuery(<ExceptionsBlock />)
  expect(await screen.findByText("Nenhuma em vigor.")).toBeTruthy()
})

it("mostra a situação do verificador e avisa quando a base está velha", async () => {
  api.getImageSecurity.mockResolvedValue(
    security({ dbOld: true, dbError: "sem espaço", dbTriedAt: "2026-12-20T12:00:00Z" })
  )
  renderWithQuery(<ImageStatus />, admin)
  expect(await screen.findByText(/Tem mais de 7 dias/)).toBeTruthy()
  expect(screen.getByText(/falhou: sem espaço/)).toBeTruthy()
  expect(screen.getByText("3 altas", { exact: false })).toBeTruthy()
})

it("mostra as falhas do navegador das sandboxes, só onde ele é oferecido", async () => {
  const { unmount } = renderWithQuery(<ImageStatus />, admin)
  expect(await screen.findByText("Imagem da plataforma")).toBeTruthy()
  expect(screen.queryByText("Navegador das sandboxes")).toBeNull()
  unmount()
  api.getImageSecurity.mockResolvedValue(security({ browser: check({ base: { ...none, critical: 2 } }) }))
  renderWithQuery(<ImageStatus />, admin)
  const row = (await screen.findByText("Navegador das sandboxes")).parentElement!
  expect(within(row).getByText("2 críticas", { exact: false })).toBeTruthy()
  expect(within(row).getByText(/Construir a imagem\s+de novo/)).toBeTruthy()
})

it("sem verificador e sem cofre, diz o que falta", async () => {
  api.getImageSecurity.mockResolvedValue(
    security({ scanner: false, signingKey: undefined, base: check({ status: "unverified", reason: "desligado" }) })
  )
  renderWithQuery(<ImageStatus />, admin)
  expect(await screen.findByText("Esta instalação não verifica imagens")).toBeTruthy()
  expect(screen.getByText("Não verificada: desligado", { exact: false })).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Trocar a chave" })).toBeNull()
})

it("troca a chave, e a que vazou invalida as imagens", async () => {
  renderWithQuery(<ImageStatus />, admin)
  await userEvent.click(await screen.findByRole("button", { name: "Trocar a chave" }))
  await userEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Trocar a chave" }))
  await waitFor(() => expect(api.rotateSigningKey).toHaveBeenCalledWith(false))
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())

  api.rotateSigningKey.mockResolvedValue({ key: "SHA256:nova", refused: 2 })
  await userEvent.click(screen.getByRole("button", { name: "Trocar a chave" }))
  await userEvent.click(await screen.findByRole("checkbox", { name: "A chave atual pode ter vazado" }))
  await userEvent.click(screen.getByRole("button", { name: "Trocar e invalidar as imagens" }))
  await waitFor(() => expect(api.rotateSigningKey).toHaveBeenLastCalledWith(true))
  await waitFor(() =>
    expect(toast.success).toHaveBeenLastCalledWith("Chave trocada", {
      description: "2 imagens precisam ser construídas de novo.",
    })
  )
})
