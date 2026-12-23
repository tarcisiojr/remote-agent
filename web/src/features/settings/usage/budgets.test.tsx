import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { toast } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { api, ApiError, type Budgets, type UsageQuery, type UsageReport } from "@/lib/api"
import { ADMIN_CAN, ANA, renderWithQuery, TEAM_WEB } from "@/test/render"
import { UsageSection } from "./usage-section"

vi.mock("sonner", () => ({ toast: { error: vi.fn(), success: vi.fn() } }))

const UNIT = 1_000_000
const price = { currency: "BRL", cpuHour: 0.1 * UNIT, gbHour: 25_000, timeZone: "America/Sao_Paulo" }
const totals: UsageReport["totals"] = {
  runSeconds: 3600,
  cpuSeconds: 7200,
  memoryMbSeconds: 0,
  byKind: { person: 3600, task: 0, reserve: 0 },
  sessions: { total: 1, assisted: 1, autonomous: 0, byAgent: [] },
  tasks: { total: 0, done: 0, failed: 0, stopped: 0, canceled: 0, active: 0 },
}
const month = { month: "2026-12", currency: "BRL" }
const budgets: Budgets = {
  price,
  teams: [
    { teamId: "a", teamName: "API", ...month, amount: 1000 * UNIT, spent: 820 * UNIT, on: 3, running: 5 },
    { teamId: "b", teamName: "Busca", ...month, amount: 100 * UNIT, spent: 104.5 * UNIT, on: 1, block: true },
    { teamId: "c", teamName: "Catálogo", ...month, spent: 12.3 * UNIT, unknownResources: true, on: 0 },
  ],
}
const stored: Budgets = { teams: [{ teamId: "a", teamName: "API", amount: 5 * UNIT, on: 2 }] }

let priced = true
const report = (query: UsageQuery): UsageReport => {
  const all = { ...totals, ...(priced && { cost: 1004.37 * UNIT }) }
  return {
    ...query,
    measuredSince: "2020-01-01T00:00:00Z",
    unknownResources: true,
    ...(priced && { currency: "BRL" }),
    totals: all,
    ...(query.scope === "organization" && { teams: [{ ...all, kind: "team", teamId: "a", name: "API" }] }),
  }
}

const admin = { ...ANA, can: ADMIN_CAN }
const auditor = { ...ANA, can: ["usage:read"] }
const maintainer = { ...ANA, teams: [{ ...TEAM_WEB, can: ["team:view", "team:usage"] }] }
const user = userEvent.setup()
const button = (name: string) => screen.findByRole("button", { name })

async function fill(label: string, value: string) {
  const input = screen.getByLabelText(label)
  await user.clear(input)
  if (value) await user.type(input, value)
}

beforeEach(() => {
  priced = true
  vi.clearAllMocks()
  vi.spyOn(api, "getUsage").mockImplementation(async (query) => report(query))
  vi.spyOn(api, "listTeams").mockRejectedValue(new Error("sem lista"))
  vi.spyOn(api, "getBudgets").mockResolvedValue(budgets)
  vi.spyOn(api, "setUsagePrice").mockResolvedValue()
  vi.spyOn(api, "deleteUsagePrice").mockResolvedValue()
  vi.spyOn(api, "setTeamBudget").mockResolvedValue()
  vi.spyOn(api, "deleteTeamBudget").mockResolvedValue()
})
afterEach(() => vi.restoreAllMocks())

describe("custo no uso", () => {
  it("aparece no resumo e por time, com o que ficou de fora", async () => {
    renderWithQuery(<UsageSection />, auditor)
    expect(await screen.findByText("1.004,37 BRL")).toBeVisible()
    expect(screen.getByText(/Não inclui o uso do modelo, disco nem rede/)).toBeVisible()
    expect(screen.getByText(/O custo real é maior\./)).toBeVisible()
    const table = screen.getByRole("table", { name: "Uso por time" })
    expect(within(table).getByRole("columnheader", { name: "Custo (BRL)" })).toBeVisible()
    expect(within(table).getByRole("cell", { name: "1.004,37" })).toBeVisible()
    // O auditor vê o custo, mas não configura.
    expect(screen.queryByText("Preço e orçamentos")).not.toBeInTheDocument()
    expect(api.getBudgets).not.toHaveBeenCalled()
  })

  it("sem preço, nada fala em custo a quem não administra", async () => {
    priced = false
    renderWithQuery(<UsageSection />, auditor)
    expect(await screen.findByText("2 vCPU·h")).toBeVisible()
    expect(document.body).not.toHaveTextContent(/custo|preço|orçamento/i)
  })
})

describe("orçamento de um time", () => {
  async function openTeam() {
    renderWithQuery(<UsageSection />, maintainer)
    await user.click(await screen.findByRole("combobox", { name: "Uso de" }))
    await user.click(await screen.findByRole("option", { name: "Web" }))
  }

  it("o maintainer vê o gasto, a verba e o que falta, sem poder mudar", async () => {
    vi.spyOn(api, "getTeamBudget").mockResolvedValue(budgets.teams[0])
    await openTeam()
    expect(await screen.findByText("Orçamento de dezembro")).toBeVisible()
    expect(screen.getByText("820,00 de 1.000,00 BRL")).toBeVisible()
    expect(screen.getByText("82% usado")).toBeVisible()
    expect(screen.getByText(/Faltam 180,00 BRL para atingir/)).toBeVisible()
    expect(screen.queryByRole("button", { name: /orçamento/i })).not.toBeInTheDocument()
  })

  it("diz quanto passou", async () => {
    vi.spyOn(api, "getTeamBudget").mockResolvedValue(budgets.teams[1])
    await openTeam()
    expect(await screen.findByText("Orçamento atingido: 104%")).toBeVisible()
    expect(screen.getByText(/Passou 4,50 BRL do valor/)).toBeVisible()
    expect(screen.queryByText(/O gasto real é maior/)).not.toBeInTheDocument()
  })

  it("quando impede, diz até quando", async () => {
    vi.spyOn(api, "getTeamBudget").mockResolvedValue(budgets.teams[1])
    await openTeam()
    expect(
      await screen.findByText(/Novas sandboxes esperam até 1º de janeiro; o que está ligado continua/)
    ).toBeVisible()
  })

  it("só com o limite de ligadas, mostra quantas há", async () => {
    vi.spyOn(api, "getTeamBudget").mockResolvedValue({ teamId: "a", teamName: "API", on: 2, running: 2 })
    await openTeam()
    expect(await screen.findByText("2 de 2 ligadas: limite atingido")).toBeVisible()
    expect(screen.getByText("Limite do time")).toBeVisible()
  })

  it("diz quando o gasto está incompleto", async () => {
    vi.spyOn(api, "getTeamBudget").mockResolvedValue({ ...budgets.teams[0], unknownResources: true })
    await openTeam()
    expect(await screen.findByText(/O gasto real é maior: parte do tempo não tem os recursos/)).toBeVisible()
  })

  it("sem orçamento, nada aparece; na falha, dá para tentar de novo", async () => {
    const get = vi.spyOn(api, "getTeamBudget").mockRejectedValueOnce(new Error("sem rede"))
    get.mockResolvedValue(budgets.teams[2])
    await openTeam()
    expect(await screen.findByText(/carregar o orçamento do time: sem rede/)).toBeVisible()
    await user.click(await button("Tentar de novo"))
    await waitFor(() => expect(screen.queryByText(/sem rede/)).not.toBeInTheDocument())
    expect(screen.queryByText(/Orçamento de/)).not.toBeInTheDocument()
  })
})

describe("preço e orçamentos", () => {
  it("sem preço, convida a definir um, e o salva em milionésimos", async () => {
    vi.mocked(api.getBudgets).mockResolvedValue(stored)
    renderWithQuery(<UsageSection />, admin)
    expect(await screen.findByText(/Defina um preço por vCPU·h e GB·h para ver o custo/)).toHaveTextContent(
      "O orçamento de 1 time está guardado."
    )
    await user.click(await button("Definir preço"))
    expect(screen.getByLabelText("Moeda")).toHaveFocus()
    expect(screen.getByLabelText("Fuso")).toHaveValue(Intl.DateTimeFormat().resolvedOptions().timeZone)
    await fill("Moeda", " BRL ")
    await user.click(await button("Salvar preço"))
    expect(screen.getByRole("alert")).toHaveTextContent("Dê um preço à vCPU·h ou ao GB·h")
    await fill("Preço da vCPU·h", "abc")
    expect(screen.getByRole("alert")).toHaveTextContent("Use um valor de zero a um bilhão")
    await user.click(await button("Salvar preço"))
    expect(api.setUsagePrice).not.toHaveBeenCalled()
    await fill("Preço da vCPU·h", "0,10")
    await fill("Preço do GB·h", "0,025")
    await fill("Fuso", "America/Sao_Paulo")
    await user.click(await button("Salvar preço"))
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Preço salvo"))
    expect(api.setUsagePrice).toHaveBeenCalledWith(price, false)
    expect(await button("Definir preço")).toHaveFocus()
  })

  it("trocar a moeda diz quantos times são afetados antes de salvar", async () => {
    vi.mocked(api.setUsagePrice).mockRejectedValueOnce(new ApiError(409, "currency_change", "confirme"))
    renderWithQuery(<UsageSection />, admin)
    await user.click(await button("Mudar preço"))
    await fill("Moeda", "USD")
    await user.click(await button("Salvar preço"))
    const dialog = await screen.findByRole("alertdialog")
    expect(dialog).toHaveTextContent("2 times têm orçamento em BRL. Os valores ficam iguais e passam a valer em USD.")
    expect(toast.error).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole("button", { name: "Trocar a moeda" }))
    await waitFor(() => expect(api.setUsagePrice).toHaveBeenLastCalledWith({ ...price, currency: "USD" }, true))
  })

  it("mostra o motivo quando o preço é recusado, e o formulário fica", async () => {
    vi.mocked(api.setUsagePrice).mockRejectedValue(new ApiError(422, "validation_failed", "fuso desconhecido"))
    renderWithQuery(<UsageSection />, admin)
    await user.click(await button("Mudar preço"))
    await user.click(await button("Salvar preço"))
    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith("O preço não foi salvo", { description: "fuso desconhecido" })
    )
    await user.click(await button("Cancelar"))
    expect(await button("Mudar preço")).toHaveFocus()
  })

  it("remover o preço diz o que acontece com os orçamentos", async () => {
    renderWithQuery(<UsageSection />, admin)
    await user.click(await button("Remover preço"))
    const dialog = await screen.findByRole("alertdialog")
    expect(dialog).toHaveTextContent(
      "O custo some das telas, os avisos param e nenhum orçamento impede novas sandboxes. Os orçamentos ficam guardados."
    )
    await user.click(within(dialog).getByRole("button", { name: "Remover preço" }))
    await waitFor(() => expect(api.deleteUsagePrice).toHaveBeenCalled())
  })

  it("cada time tem o estado por escrito, e o orçamento muda no lugar", async () => {
    renderWithQuery(<UsageSection />, admin)
    const list = await screen.findByRole("list", { name: "Orçamentos de dezembro" })
    const rows = within(list).getAllByRole("listitem")
    expect(rows[0]).toHaveTextContent("82% usado")
    expect(rows[0]).toHaveTextContent("3 de 5 ligadas")
    expect(rows[1]).toHaveTextContent(
      "Orçamento atingido: 104%1 ligada, sem limiteNovas sandboxes esperam até 1º de janeiro"
    )
    expect(rows[2]).toHaveTextContent(
      "Gastou 12,30 BRLSem orçamentoO gasto real é maior: parte do tempo não tem os recursos registrados.0 ligadas, sem limite"
    )
    expect(rows[0]).not.toHaveTextContent("O gasto real é maior")
    expect(screen.getByText(/0,10 por vCPU·h e 0,025 por GB·h, em BRL/)).toBeVisible()
    expect(screen.getByText(/Sandboxes sem time não entram em nenhum orçamento/)).toHaveTextContent(
      "Em 80% do orçamento, avisamos os maintainers do time ou, se não há nenhum, a administração. " +
        "Em 100%, avisamos os maintainers e a administração."
    )

    await user.click(await button("Definir orçamento e limite de Catálogo"))
    const input = screen.getByLabelText("Orçamento mensal, em BRL")
    expect(input).toHaveFocus()
    await user.type(input, "0{Enter}")
    expect(screen.getByRole("alert")).toHaveTextContent("maior que zero")
    expect(api.setTeamBudget).not.toHaveBeenCalled()
    await user.clear(input)
    await user.type(input, "1.500,50{Enter}")
    await waitFor(() => expect(api.setTeamBudget).toHaveBeenCalledWith("c", { amount: 1500.5 * UNIT }))
    await waitFor(() => expect(toast.success).toHaveBeenCalledWith("Catálogo: mudanças salvas"))
    expect(await button("Definir orçamento e limite de Catálogo")).toHaveFocus()

    await user.click(await button("Mudar orçamento e limite de API"))
    expect(screen.getByLabelText("Orçamento mensal, em BRL")).toHaveValue("1000")
    await user.click(await button("Deixar sem orçamento"))
    await waitFor(() => expect(api.deleteTeamBudget).toHaveBeenCalledWith("a"))
  })

  it("impedir e limitar dizem o efeito antes de salvar", async () => {
    renderWithQuery(<UsageSection />, admin)
    await user.click(await button("Mudar orçamento e limite de API"))
    const block = screen.getByRole("checkbox", { name: "Impedir novas sandboxes ao atingir o orçamento" })
    expect(block).not.toBeChecked()
    expect(block).toHaveAccessibleDescription(/O que está ligado continua, e as pessoas ainda retomam as suas/)
    await user.click(block)
    expect(screen.queryByText(/já gastou este valor/)).not.toBeInTheDocument()
    await fill("Orçamento mensal, em BRL", "500")
    expect(screen.getByText(/já gastou este valor: ao salvar, novas sandboxes esperam até 1º de janeiro/)).toBeVisible()
    await fill("Limite de sandboxes ligadas", "2")
    expect(screen.getByText(/O time tem 3 sandboxes ligadas agora. Nenhuma é desligada/)).toBeVisible()
    await user.click(await button("Salvar"))
    await waitFor(() =>
      expect(api.setTeamBudget).toHaveBeenCalledWith("a", { amount: 500 * UNIT, block: true, running: 2 })
    )
  })

  it("salvar manda só o que mudou, e nada se nada mudou", async () => {
    renderWithQuery(<UsageSection />, admin)
    await user.click(await button("Mudar orçamento e limite de API"))
    await user.click(await button("Salvar"))
    expect(await button("Mudar orçamento e limite de API")).toHaveFocus()
    expect(api.setTeamBudget).not.toHaveBeenCalled()

    await user.click(await button("Mudar orçamento e limite de API"))
    await user.click(screen.getByRole("checkbox"))
    await user.click(await button("Salvar"))
    await waitFor(() => expect(api.setTeamBudget).toHaveBeenCalledWith("a", { block: true }))
  })

  it("impedir exige um orçamento, e o limite, um número que sirva", async () => {
    renderWithQuery(<UsageSection />, admin)
    await user.click(await button("Definir orçamento e limite de Catálogo"))
    await user.click(screen.getByRole("checkbox"))
    await user.click(await button("Salvar"))
    expect(screen.getByRole("alert")).toHaveTextContent("maior que zero")
    await user.click(screen.getByRole("checkbox"))
    for (const wrong of ["0", "-1", "dez", "10001"]) {
      await fill("Limite de sandboxes ligadas", wrong)
      await user.click(await button("Salvar"))
      expect(screen.getByRole("alert")).toHaveTextContent("de 1 a 10.000")
    }
    expect(api.setTeamBudget).not.toHaveBeenCalled()
    await fill("Limite de sandboxes ligadas", "4")
    await user.click(await button("Salvar"))
    await waitFor(() => expect(api.setTeamBudget).toHaveBeenCalledWith("c", { running: 4 }))
  })

  it("sem preço, dá para limitar as ligadas", async () => {
    vi.mocked(api.getBudgets).mockResolvedValue(stored)
    renderWithQuery(<UsageSection />, admin)
    const list = await screen.findByRole("list", { name: "Limite de ligadas por time" })
    expect(within(list).getByRole("listitem")).toHaveTextContent("APIDefinir2 ligadas, sem limite")
    await user.click(await button("Definir limite de API"))
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Deixar sem orçamento" })).not.toBeInTheDocument()
    expect(screen.getByLabelText("Limite de sandboxes ligadas")).toHaveFocus()
    await user.keyboard("3{Enter}")
    await waitFor(() => expect(api.setTeamBudget).toHaveBeenCalledWith("a", { running: 3 }))
  })

  it("na falha ao carregar, dá para tentar de novo", async () => {
    vi.mocked(api.getBudgets).mockRejectedValueOnce(new Error("sem rede"))
    renderWithQuery(<UsageSection />, admin)
    expect(await screen.findByText(/carregar o preço e os orçamentos: sem rede/)).toBeVisible()
    await user.click(await button("Tentar de novo"))
    expect(await button("Mudar preço")).toBeVisible()
  })
})
