import { screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { makeSession } from "@/test/session"
import { SessionTitle } from "./session-title"

const { api } = vi.hoisted(() => ({ api: { getWork: vi.fn() } }))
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

beforeEach(() => vi.clearAllMocks())

it("mostra só o nome enquanto a sessão não existe", () => {
  renderWithQuery(<SessionTitle session={null} requested={requested} now={now} />)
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
  renderWithQuery(<SessionTitle session={makeSession({ sandboxLabel: "Login" })} requested={requested} now={now} />)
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
  const view = renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} now={now} />)
  await userEvent.click(screen.getByRole("button", { name: "fix: vínculos e atividade" }))
  expect(await screen.findByText(/Nada ligado a esta sandbox ainda/)).toBeTruthy()
  expect(screen.queryByText("Atividade")).toBeNull()
  view.unmount()

  api.getWork.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} now={now} />)
  await userEvent.click(screen.getByRole("button", { name: "fix: vínculos e atividade" }))
  expect(await screen.findByText("Não foi possível carregar os vínculos: fora do ar")).toBeTruthy()
})

it("diz quando o título do vínculo é só do dono", async () => {
  api.getWork.mockResolvedValue({ links: [link({ title: "", titleHidden: true })], activity: [] })
  renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} now={now} />)
  await userEvent.click(screen.getByRole("button", { name: /vínculos e atividade/ }))
  expect((await screen.findByText("Texto visível só para o dono")).closest("a")?.textContent).toContain("#7")
})

it("diz quando o texto da atividade é só do dono", async () => {
  api.getWork.mockResolvedValue({
    links: [],
    activity: [{ id: "a1", action: "agent.ask", detailHidden: true, at: "2026-12-20T11:00:00Z" }],
  })
  renderWithQuery(<SessionTitle session={makeSession({})} requested={requested} now={now} />)
  await userEvent.click(screen.getByRole("button", { name: /vínculos e atividade/ }))
  expect(await screen.findByText("Texto visível só para o dono")).toBeTruthy()
})
