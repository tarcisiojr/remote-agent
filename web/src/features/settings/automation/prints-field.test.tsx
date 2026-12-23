import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Trigger } from "@/lib/api"
import { OWNER_CAN, renderWithQuery } from "@/test/render"
import { PrintsEditor } from "./prints-field"

const { api, toast } = vi.hoisted(() => ({
  api: { updateTrigger: vi.fn(), getTriggerPrintAudience: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const trigger = {
  id: "trg-1",
  provider: "gitlab",
  can: OWNER_CAN.trigger,
  repoUrl: "https://gitlab.com/acme/api",
  prints: null,
} as unknown as Trigger

beforeEach(() => {
  vi.clearAllMocks()
  api.updateTrigger.mockResolvedValue(trigger)
  api.getTriggerPrintAudience.mockResolvedValue({ audience: "public" })
})

const choose = async (name: string) => {
  await userEvent.click(screen.getByRole("combobox", { name: "Prints no MR" }))
  await userEvent.click(await screen.findByRole("option", { name }))
}
const save = () => userEvent.click(screen.getByRole("button", { name: "Salvar" }))

it("quem liga lê que ninguém olha a imagem antes", async () => {
  renderWithQuery(<PrintsEditor trigger={trigger} />)
  await userEvent.click(screen.getByRole("button", { name: /^Não publica prints/ }))
  expect(screen.queryByText("Ninguém olha a imagem antes.")).toBeNull()
  await choose("O agente publica até 3 prints por MR")
  expect(screen.getByText("Ninguém olha a imagem antes.")).toBeTruthy()
  expect(await screen.findByText(/qualquer pessoa na internet vê a imagem/)).toBeTruthy()
  await save()
  await waitFor(() =>
    expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { prints: { max: 3, audience: "public" } })
  )
})

it("desliga, mesmo com um limite que não está na lista", async () => {
  api.updateTrigger.mockRejectedValueOnce(new Error("sem permissão"))
  renderWithQuery(<PrintsEditor trigger={{ ...trigger, prints: { max: 4, audience: "project" } }} />)
  await userEvent.click(screen.getByRole("button", { name: /^Publica até 4 prints por MR/ }))
  await choose("Só a pessoa publica")
  await save()
  await waitFor(() => expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { printsOff: true }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})

it("sem saber quem veria as imagens, não deixa ligar", async () => {
  api.getTriggerPrintAudience.mockRejectedValueOnce(new Error("GitLab indisponível"))
  renderWithQuery(<PrintsEditor trigger={trigger} />)
  await userEvent.click(screen.getByRole("button", { name: /^Não publica prints/ }))
  await choose("O agente publica até 1 print por MR")
  await userEvent.click(await screen.findByRole("button", { name: /Tentar/ }))
  expect(await screen.findByText(/qualquer pessoa na internet/)).toBeTruthy()
  expect(screen.getByRole<HTMLButtonElement>("button", { name: "Salvar" }).disabled).toBe(false)
})

it("no GitHub, diz por que não dá e não deixa ligar", async () => {
  renderWithQuery(<PrintsEditor trigger={{ ...trigger, provider: "github" }} />)
  await userEvent.click(screen.getByRole("button", { name: /^Não publica prints/ }))
  expect(await screen.findByText(/não tem uma API documentada/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Salvar" })).toBeNull()
})

it("quem só vê o gatilho lê o que ele faz", () => {
  renderWithQuery(
    <PrintsEditor trigger={{ ...trigger, can: [], prints: { max: 1, audience: "project" } } as Trigger} />
  )
  expect(screen.getByText("Publica até 1 print por MR")).toBeTruthy()
  expect(screen.queryByRole("button")).toBeNull()
})
