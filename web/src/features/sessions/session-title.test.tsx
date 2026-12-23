import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { makeSession } from "@/test/session"
import { SessionTitle } from "./session-title"

const { api } = vi.hoisted(() => ({
  api: { getWork: vi.fn(), getSandboxProfile: vi.fn(), applySandboxProfile: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))

const now = new Date("2026-12-20T12:00:00Z")
const requested = { sandboxId: "sbx-1", name: "fix" }

const link = (p: object) => ({
  kind: "issue",
  source: "github",
  ref: "#7",
  title: "Corrige login",
  url: "https://github.com/dono/api/issues/7",
  state: "",
  session: "",
  origin: true,
  createdAt: "2026-12-20T11:00:00Z",
  ...p,
})

const noProfile = { applied: false, hash: "", layers: [], outdated: false, noMcp: false, error: "" }
const layer = (p: object) => ({
  level: "team",
  kind: "skill",
  itemId: "p1",
  name: "deploy",
  version: 1,
  hash: "h",
  ...p,
})

beforeEach(() => {
  vi.clearAllMocks()
  api.getSandboxProfile.mockResolvedValue(noProfile)
})

it("mostra só o nome enquanto a sessão não existe", () => {
  renderWithQuery(<SessionTitle session={null} requested={requested} others={[]} now={now} />)
  expect(screen.getByRole("heading", { name: "fix" })).toBeTruthy()
  expect(api.getWork).not.toHaveBeenCalled()
})

it("abre os vínculos e a atividade da sandbox", async () => {
  api.getWork.mockResolvedValue({
    links: [
      link({}),
      link({
        kind: "change",
        ref: "!3",
        title: "",
        url: "https://gitlab.com/g/p/-/merge_requests/3",
        source: "gitlab",
        state: "open",
        origin: false,
      }),
      link({ kind: "document", source: "notas", ref: "", title: "", url: "arquivo-local", origin: false }),
      link({ kind: "desconhecido", ref: "", title: "Outra coisa", url: "https://x", origin: false }),
    ],
    activity: [
      { id: "a1", action: "sandbox.create", detail: "blueprint=auto", at: "2026-12-20T11:00:00Z" },
      { id: "a2", action: "session.create", detail: "", at: "2026-12-20T11:30:00Z" },
    ],
  })
  renderWithQuery(
    <SessionTitle session={makeSession({ sandboxLabel: "Login" })} requested={requested} others={[]} now={now} />
  )
  await userEvent.click(screen.getByRole("button", { name: "fix: vínculos e atividade" }))
  expect((await screen.findByText("Corrige login")).closest("a")?.getAttribute("href")).toContain("/issues/7")
  expect(screen.getAllByText("!3").length).toBeGreaterThan(0)
  expect(screen.getByText("aberto")).toBeTruthy()
  expect(screen.getByText("arquivo-local").closest("a")).toBeNull()
  expect(screen.getByText("Sandbox criada")).toBeTruthy()
  expect(screen.getByText("blueprint=auto")).toBeTruthy()
})

it("explica quando não há vínculos e avisa a falha", async () => {
  api.getWork.mockResolvedValueOnce({ links: [], activity: [] })
  const view = renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} others={[]} now={now} />)
  await userEvent.click(screen.getByRole("button", { name: "fix: vínculos e atividade" }))
  expect(await screen.findByText(/Nada ligado a esta sandbox ainda/)).toBeTruthy()
  expect(screen.queryByText("Atividade")).toBeNull()
  view.unmount()

  api.getWork.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} others={[]} now={now} />)
  await userEvent.click(screen.getByRole("button", { name: "fix: vínculos e atividade" }))
  expect(await screen.findByText("Não foi possível carregar os vínculos: fora do ar")).toBeTruthy()
})

it("diz quando o título do vínculo é só do dono", async () => {
  api.getWork.mockResolvedValue({ links: [link({ title: "", titleHidden: true })], activity: [] })
  renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} others={[]} now={now} />)
  await userEvent.click(screen.getByRole("button", { name: /vínculos e atividade/ }))
  expect((await screen.findByText("Texto visível só para o dono")).closest("a")?.textContent).toContain("#7")
})

it("diz quando o texto da atividade é só do dono", async () => {
  api.getWork.mockResolvedValue({
    links: [],
    activity: [{ id: "a1", action: "agent.ask", detailHidden: true, at: "2026-12-20T11:00:00Z" }],
  })
  renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} others={[]} now={now} />)
  await userEvent.click(screen.getByRole("button", { name: /vínculos e atividade/ }))
  expect(await screen.findByText("Texto visível só para o dono")).toBeTruthy()
})

it("não fala de perfil quando ninguém usa", async () => {
  api.getWork.mockResolvedValue({ links: [], activity: [] })
  renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} others={[]} now={now} />)
  await userEvent.click(screen.getByRole("button", { name: "fix: vínculos e atividade" }))
  await screen.findByText("Vínculos")
  expect(screen.queryByText("Perfil")).toBeNull()
})

it("avisa que há perfil novo e aplica quando a pessoa pede", async () => {
  api.getWork.mockResolvedValue({ links: [], activity: [] })
  const layers = [
    layer({ level: "organization", kind: "instructions", name: "" }),
    layer({ level: "organization", name: "abrir-mr" }),
    layer({}),
  ]
  api.getSandboxProfile.mockResolvedValue({
    ...noProfile,
    applied: true,
    appliedAt: "2026-12-20T10:00:00Z",
    layers,
    outdated: true,
    error: "faltou espaço",
  })
  api.applySandboxProfile.mockRejectedValueOnce(new Error("desligada")).mockImplementationOnce(async () => {
    const fresh = { ...noProfile, applied: true, layers: [layer({ level: "person", name: "minha" })] }
    api.getSandboxProfile.mockResolvedValue(fresh)
    return fresh
  })
  renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} others={[]} now={now} />)
  expect(await screen.findByRole("button", { name: /vínculos e atividade; há perfil novo$/ })).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Há perfil novo" }))
  expect(await screen.findByText("abrir-mr")).toBeTruthy()
  expect(screen.getByText("deploy")).toBeTruthy()
  expect(screen.getByRole("alert").textContent).toContain("faltou espaço")
  expect(api.applySandboxProfile).not.toHaveBeenCalled()

  await userEvent.click(screen.getByRole("button", { name: "Aplicar perfil novo" }))
  expect(screen.getByRole("button", { name: "Há perfil novo", hidden: true })).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Aplicar perfil novo" }))
  expect(await screen.findByText("minha")).toBeTruthy()
  expect(screen.queryByRole("button", { name: /perfil novo/ })).toBeNull()
  // O botão sumiu, mas o teclado segue no painel: Esc o fecha.
  expect(document.activeElement).toBe(screen.getByRole("dialog"))
  await userEvent.keyboard("{Escape}")
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
})

it("diz quando a sandbox está sem perfil e quando não dá para saber", async () => {
  api.getWork.mockResolvedValue({ links: [], activity: [] })
  api.getSandboxProfile.mockResolvedValue({ ...noProfile, error: "sem rede" })
  const view = renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} others={[]} now={now} />)
  await userEvent.click(screen.getByRole("button", { name: "fix: vínculos e atividade" }))
  expect(await screen.findByText("Esta sandbox está sem nada dos perfis.")).toBeTruthy()
  expect(screen.getByRole("button", { name: "Tentar de novo" })).toBeTruthy()
  view.unmount()

  api.getSandboxProfile.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} others={[]} now={now} />)
  await userEvent.click(screen.getByRole("button", { name: "fix: vínculos e atividade" }))
  expect(await screen.findByText("Não foi possível carregar o perfil: fora do ar")).toBeTruthy()
})

it("o título cortado continua inteiro no nome acessível e no painel", async () => {
  api.getWork.mockResolvedValue({ links: [], activity: [] })
  const label = "issue-12-corrigir-login"
  const props = { requested, others: ["issue-12-corrigir-senha"], now }
  const view = renderWithQuery(<SessionTitle session={makeSession({ label })} {...props} />)
  await userEvent.click(screen.getByRole("button", { name: `${label}: vínculos e atividade` }))
  expect(await within(await screen.findByRole("dialog")).findByText(label)).toBeTruthy()
  view.unmount()

  // Antes de a sessão existir, vale o nome pedido.
  renderWithQuery(<SessionTitle session={null} {...props} requested={{ ...requested, name: label }} />)
  expect(screen.getByRole("heading", { name: label })).toBeTruthy()
})

it("diz se a pessoa ou uma automação abriu a sessão", async () => {
  api.getWork.mockResolvedValue({ links: [], activity: [] })
  renderWithQuery(
    <SessionTitle session={makeSession({ mode: "autonomous" })} requested={requested} others={[]} now={now} />
  )
  await userEvent.click(screen.getByRole("button", { name: /vínculos e atividade/ }))
  expect(await screen.findByText("Autônoma: uma automação abriu esta sessão.")).toBeTruthy()
})

it("diz que os servidores MCP não chegam a uma sandbox de antes deles", async () => {
  api.getWork.mockResolvedValue({ links: [], activity: [] })
  api.getSandboxProfile.mockResolvedValue({ ...noProfile, applied: true, noMcp: true })
  renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} others={[]} now={now} />)
  await userEvent.click(await screen.findByRole("button", { name: /vínculos e atividade/ }))
  expect(await screen.findByText(/esta sandbox é de antes deles/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Aplicar perfil novo" })).toBeNull()
})
