import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { LoginPlace } from "@/lib/api"
import { renderWithQuery } from "@/test/render"
import { LoginsSection } from "./logins-section"

const { api, toast } = vi.hoisted(() => ({
  api: { listLoginPlaces: vi.fn(), endLoginPlace: vi.fn(), endLoginPlaces: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))
vi.mock("sonner", () => ({ toast }))

const place = (p: Partial<LoginPlace>): LoginPlace => ({
  id: "lgn-1",
  device: "Chrome no macOS",
  createdAt: "2026-12-23T10:00:00Z",
  lastSeenAt: "2026-12-23T11:00:00Z",
  endsAt: "2026-12-23T22:00:00Z",
  current: false,
  ...p,
})
let places: LoginPlace[]

beforeEach(() => {
  vi.clearAllMocks()
  places = [
    place({ current: true }),
    place({ id: "lgn-2", device: "Safari no iPad" }),
    place({ id: "lgn-3", device: "" }),
  ]
  api.listLoginPlaces.mockImplementation(async () => places)
  api.endLoginPlace.mockImplementation(async (id: string) => {
    places = places.filter((p) => p.id !== id)
  })
  api.endLoginPlaces.mockImplementation(async () => {
    places = places.filter((p) => p.current)
    return { logoutUrl: "" }
  })
})

it("mostra onde a pessoa entrou e sai de um dos lugares", async () => {
  renderWithQuery(<LoginsSection />)
  const mine = (await screen.findByText("este navegador")).closest("li")!
  expect(within(mine).getByText("Chrome no macOS")).toBeTruthy()
  expect(within(mine).queryByRole("button")).toBeNull()
  expect(screen.getByText("Navegador desconhecido")).toBeTruthy()

  await userEvent.click(screen.getByRole("button", { name: /^Sair de Safari no iPad/ }))
  expect(api.endLoginPlace).toHaveBeenCalledWith("lgn-2")
  await waitFor(() => expect(screen.queryByText("Safari no iPad")).toBeNull())
  expect(toast.success).toHaveBeenCalledWith("Login encerrado: Safari no iPad")
})

it("sai dos outros, e o botão some quando só resta este", async () => {
  renderWithQuery(<LoginsSection />)
  await userEvent.click(await screen.findByRole("button", { name: "Sair dos outros" }))
  expect(api.endLoginPlaces).toHaveBeenCalledWith(true)
  await waitFor(() => expect(screen.queryByRole("button", { name: "Sair dos outros" })).toBeNull())
  expect(screen.getByText("Chrome no macOS")).toBeTruthy()
})

const endAll = async () => {
  await userEvent.click(await screen.findByRole("button", { name: "Sair de todos os navegadores" }))
  const dialog = await screen.findByRole("alertdialog")
  expect(api.endLoginPlaces).not.toHaveBeenCalled()
  const text = dialog.textContent
  await userEvent.click(within(dialog).getByRole("button", { name: "Sair de todos" }))
  await waitFor(() => expect(api.endLoginPlaces).toHaveBeenCalledWith(false))
  return text
}

it("sair de todos pede confirmação e sai também do provedor", async () => {
  const assign = vi.fn()
  vi.stubGlobal("location", { ...window.location, assign })
  api.endLoginPlaces.mockResolvedValue({ logoutUrl: "https://sso.example.com/sair" })
  renderWithQuery(<LoginsSection />)
  expect(await endAll()).toMatch(/Nos outros navegadores, a sua conta no provedor de login pode continuar aberta/)
  await waitFor(() => expect(assign).toHaveBeenCalledWith("https://sso.example.com/sair"))
  vi.unstubAllGlobals()
})

it("quem entra com senha volta à entrada, sem provedor de que sair", async () => {
  const assign = vi.fn()
  vi.stubGlobal("location", { ...window.location, assign })
  renderWithQuery(<LoginsSection />, { local: true })
  expect(await endAll()).not.toMatch(/provedor/)
  await waitFor(() => expect(assign).toHaveBeenCalledWith("/"))
  vi.unstubAllGlobals()
})

it("diz o que falhou, e tenta de novo", async () => {
  api.listLoginPlaces.mockRejectedValueOnce(new Error("fora do ar"))
  api.endLoginPlace.mockRejectedValue(new Error("fora do ar"))
  renderWithQuery(<LoginsSection />)
  await userEvent.click(await screen.findByRole("button", { name: /Tentar de novo/ }))
  await userEvent.click(await screen.findByRole("button", { name: /^Sair de Safari/ }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  expect(screen.getByText("Safari no iPad")).toBeTruthy()
})
