import { screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { TeamLimits as Limits } from "@/lib/api"
import { policy, renderWithQuery } from "@/test/render"
import { TeamLimits } from "./team-limits"

const { api } = vi.hoisted(() => ({ api: { getPolicy: vi.fn() } }))
vi.mock("@/lib/api", () => ({ api }))

beforeEach(() => {
  vi.clearAllMocks()
  api.getPolicy.mockResolvedValue(policy({ keepSuspended: 0 }))
})

function open(limits?: Limits) {
  const onChange = vi.fn()
  renderWithQuery(<TeamLimits limits={limits} disabled={false} onChange={onChange} />)
  return onChange
}

const optionsOf = async (name: string) => {
  await userEvent.click(await screen.findByRole("combobox", { name }))
  return (await screen.findAllByRole("option")).map((o) => o.textContent)
}

it("só oferece tempos menores que os da organização", async () => {
  const onChange = open()
  expect(await optionsOf("Suspender quando ficar inativa")).toEqual([
    "Da organização (4 horas)",
    "30 minutos",
    "1 hora",
    "2 horas",
  ])
  await userEvent.click(screen.getByRole("option", { name: "1 hora" }))
  expect(onChange).toHaveBeenCalledWith({ idleSuspend: 3600 })
})

it("onde a organização nunca apaga, o time escolhe qualquer prazo", async () => {
  open()
  expect(await optionsOf("Apagar a suspensa após")).toEqual([
    "Da organização (nunca)",
    "7 dias",
    "14 dias",
    "30 dias",
    "60 dias",
    "90 dias",
    "180 dias",
  ])
})

it("o time só encurta a validade do acesso", async () => {
  const onChange = open()
  expect(await optionsOf("Validade do acesso à plataforma")).toEqual([
    "Da organização (1 hora)",
    "5 minutos",
    "15 minutos",
    "30 minutos",
  ])
  await userEvent.click(screen.getByRole("option", { name: "15 minutos" }))
  expect(onChange).toHaveBeenCalledWith({ agentTokenTTL: 900 })
})

it("distingue proibir de herdar", async () => {
  const onChange = open({ keepOnMax: 0 })
  const field = await screen.findByRole("combobox", { name: "Manter ligada sem uso, no máximo" })
  expect(field).toHaveTextContent("Não permitir")
  await userEvent.click(field)
  await userEvent.click(await screen.findByRole("option", { name: "Da organização (8 horas)" }))
  expect(onChange).toHaveBeenCalledWith({ keepOnMax: undefined })
})

it("diz quando o valor do time deixou de ter efeito", async () => {
  open({ idleSuspend: 5 * 3600 })
  expect(await screen.findByText("Não tem efeito hoje: a organização já usa 4 horas.")).toBeTruthy()
})

it("tira tamanhos, mas nunca o último", async () => {
  const onChange = open()
  await userEvent.click(await screen.findByRole("checkbox", { name: "Médio · 2 CPUs · 4 GB" }))
  expect(onChange).toHaveBeenCalledWith({ sizes: ["Pequeno"] })
})

it("volta a herdar os tamanhos quando todos são marcados", async () => {
  const onChange = open({ sizes: ["Pequeno"] })
  expect(await screen.findByRole("checkbox", { name: "Pequeno · 1 CPU · 2 GB" })).toHaveAttribute(
    "aria-disabled",
    "true"
  )
  await userEvent.click(screen.getByRole("checkbox", { name: "Médio · 2 CPUs · 4 GB" }))
  expect(onChange).toHaveBeenCalledWith({ sizes: undefined })
})

it("avisa quando não consegue ler a política", async () => {
  api.getPolicy.mockRejectedValueOnce(new Error("fora do ar"))
  open()
  expect(await screen.findByText(/os tempos da organização/)).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: /Tentar/ }))
  expect(await screen.findByRole("combobox", { name: "Suspender quando ficar inativa" })).toBeTruthy()
})
