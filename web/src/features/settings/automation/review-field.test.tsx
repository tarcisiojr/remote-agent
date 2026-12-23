import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { CodeReview, Trigger } from "@/lib/api"
import { OWNER_CAN, renderWithQuery } from "@/test/render"
import { ReviewEditor } from "./review-field"

const { api, toast } = vi.hoisted(() => ({
  api: { updateTrigger: vi.fn(), listReviews: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const trigger = {
  id: "trg-1",
  provider: "gitlab",
  can: OWNER_CAN.trigger,
  repoUrl: "https://gitlab.com/acme/api",
  mention: "",
  review: null,
} as unknown as Trigger

const review = (over: Partial<CodeReview>): CodeReview => ({
  id: "rev-1",
  number: 7,
  title: "Corrige o login",
  url: "https://gitlab.com/acme/api/-/merge_requests/7",
  state: "done",
  commit: "c1111111aaaa",
  comments: 1,
  updatedAt: new Date().toISOString(),
  ...over,
})

beforeEach(() => {
  vi.clearAllMocks()
  api.updateTrigger.mockResolvedValue(trigger)
  api.listReviews.mockResolvedValue([])
})

const choose = async (name: string) => {
  await userEvent.click(screen.getByRole("combobox", { name: "Revisar MRs e PRs" }))
  await userEvent.click(await screen.findByRole("option", { name }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
}

it("liga o revisor, dizendo o que ele não faz e como pedir", async () => {
  renderWithQuery(<ReviewEditor trigger={trigger} />)
  expect(api.listReviews).not.toHaveBeenCalled()
  await userEvent.click(screen.getByRole("button", { name: /^Não revisa MRs e PRs/ }))
  expect(await screen.findByText("Nenhuma revisão ainda.")).toBeTruthy()
  expect(screen.queryByText(/nunca aprova/)).toBeNull()
  await choose("Também a cada push")
  await waitFor(() => expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { review: { everyPush: true } }))
})

it("desliga o revisor", async () => {
  renderWithQuery(<ReviewEditor trigger={{ ...trigger, mention: "@robo", review: { everyPush: false } }} />)
  await userEvent.click(screen.getByRole("button", { name: /ao abrir e a pedido/ }))
  expect(await screen.findByText("@robo revisar")).toBeTruthy()
  await choose("Não revisar")
  await waitFor(() => expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { reviewOff: true }))
})

it("conta como foi cada revisão, e só abre endereços da web", async () => {
  api.listReviews.mockResolvedValue([
    review({}),
    review({ id: "rev-2", title: "", number: 8, url: "", state: "running", comments: 0 }),
    review({ id: "rev-3", title: "Grande", url: "javascript:alert(1)", state: "failed", detail: "passa de 256 KB" }),
  ])
  renderWithQuery(<ReviewEditor trigger={{ ...trigger, can: [], review: { everyPush: true } }} />)
  await userEvent.click(screen.getByRole("button", { name: /a cada push/ }))
  expect((await screen.findByRole("link", { name: "Corrige o login" })).getAttribute("href")).toContain("/7")
  expect(screen.getAllByRole("link")).toHaveLength(1)
  expect(screen.getByText(/publicada, 1 comentário/)).toBeTruthy()
  expect(screen.getByText("MR ou PR 8")).toBeTruthy()
  expect(screen.getByText("Passa de 256 KB")).toBeTruthy()
  // Quem não edita só acompanha.
  expect(screen.queryByRole("combobox")).toBeNull()
})

it("diz quando não conseguiu salvar", async () => {
  api.updateTrigger.mockRejectedValue(new Error("sem permissão"))
  renderWithQuery(<ReviewEditor trigger={trigger} />)
  await userEvent.click(screen.getByRole("button", { name: /^Não revisa/ }))
  await choose("Ao abrir e a pedido")
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})
