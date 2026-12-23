import { fireEvent, screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { toast } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi, type MockInstance } from "vitest"

import { useIsMobile } from "@/hooks/use-mobile"
import { api, ApiError, type Team, type UsageQuery, type UsageReport } from "@/lib/api"
import { ADMIN_CAN, ANA, renderWithQuery, TEAM_WEB } from "@/test/render"
import { UsageSection } from "./usage-section"

vi.mock("@/hooks/use-mobile", () => ({ useIsMobile: vi.fn(() => false) }))
vi.mock("sonner", () => ({ toast: { error: vi.fn() } }))

const HOUR = 3600
const totals: UsageReport["totals"] = {
  activePeople: 3,
  runSeconds: 10 * HOUR,
  cpuSeconds: 20 * HOUR,
  memoryMbSeconds: 40 * HOUR * 1024,
  byKind: { person: 6 * HOUR, task: 3 * HOUR, reserve: HOUR },
  sessions: { total: 5, assisted: 4, autonomous: 1, byAgent: [{ agent: "Eco", count: 4 }, { agent: "", count: 1 }] },
  tasks: { total: 5, done: 1, failed: 1, stopped: 1, canceled: 1, active: 1 },
}
const nothing: UsageReport["totals"] = {
  runSeconds: 0,
  cpuSeconds: 0,
  memoryMbSeconds: 0,
  byKind: { person: 0, task: 0, reserve: 0 },
  sessions: { total: 0, assisted: 0, autonomous: 0, byAgent: [] },
  tasks: { total: 0, done: 0, failed: 0, stopped: 0, canceled: 0, active: 0 },
}

function daysOf({ from, to }: UsageQuery) {
  const start = Date.parse(from)
  return Array.from({ length: (Date.parse(to) - start) / 86_400_000 + 1 }, (_, i) => ({
    date: new Date(start + i * 86_400_000).toISOString().slice(0, 10),
    runSeconds: i === 2 ? 10 * HOUR : 0,
    cpuSeconds: i === 2 ? 20 * HOUR : 0,
    memoryMbSeconds: i === 2 ? 40 * HOUR * 1024 : 0,
  }))
}

function report(query: UsageQuery, p: Partial<UsageReport> = {}): UsageReport {
  return {
    ...query,
    measuredSince: "2020-01-01T00:00:00Z",
    unknownResources: false,
    totals: query.scope === "me" ? { ...totals, activePeople: undefined } : totals,
    ...(query.scope !== "team" && { days: daysOf(query) }),
    ...(query.scope === "organization" && {
      teams: [
        { ...totals, kind: "team", teamId: "team-web", name: "Web" },
        { ...totals, kind: "personal", activePeople: 1 },
        { ...totals, kind: "deleted", activePeople: 0 },
      ],
    }),
    ...p,
  }
}

const maintainer = { ...ANA, teams: [{ ...TEAM_WEB, can: ["team:view", "team:usage"] }] }
const admin = { ...ANA, can: ADMIN_CAN }
const user = userEvent.setup()

async function choose(field: string, option: string) {
  await user.click(screen.getByRole("combobox", { name: field }))
  await user.click(await screen.findByRole("option", { name: option }))
}

let getUsage: MockInstance<typeof api.getUsage>

beforeEach(() => {
  vi.mocked(useIsMobile).mockReturnValue(false)
  getUsage = vi.spyOn(api, "getUsage").mockImplementation(async (query) => report(query))
  vi.spyOn(api, "listTeams").mockRejectedValue(new Error("sem lista"))
})
afterEach(() => vi.restoreAllMocks())

describe("uso", () => {
  it("abre no próprio uso, sem seletor para quem só tem ele, nem quantas pessoas", async () => {
    renderWithQuery(<UsageSection />, ANA)
    expect(await screen.findByText("20 vCPU·h")).toBeVisible()
    expect(getUsage).toHaveBeenCalledWith(
      expect.objectContaining({ scope: "me", timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone })
    )
    expect(screen.queryByRole("combobox", { name: "Uso de" })).not.toBeInTheDocument()
    expect(screen.queryByText("Pessoas ativas")).not.toBeInTheDocument()
    expect(screen.queryByText("Por time")).not.toBeInTheDocument()
    expect(screen.queryByText(/registrado na auditoria/)).not.toBeInTheDocument()
    expect(screen.getByText("40 GB·h")).toBeVisible()
    expect(screen.getByText("4 acompanhadas, 1 autônoma")).toBeVisible()
    expect(await screen.findByText("4 com Eco, 1 com agente não identificado")).toBeVisible()
    expect(screen.getByText("1 concluída, 1 com falha, 1 parada, 1 cancelada na fila, 1 em andamento")).toBeVisible()
    expect(screen.getByText(/não o que consumiram/)).toBeVisible()
    expect(screen.getByText("60%")).toBeVisible()
  })

  it("quem cuida de um time vê o dele, sem os dias e sem a organização", async () => {
    renderWithQuery(<UsageSection />, maintainer)
    await user.click(await screen.findByRole("combobox", { name: "Uso de" }))
    expect((await screen.findAllByRole("option")).map((o) => o.textContent)).toEqual(["Meu uso", "Web"])
    await user.click(screen.getByRole("option", { name: "Web" }))
    expect(await screen.findByText("Pessoas ativas")).toBeVisible()
    expect(getUsage).toHaveBeenLastCalledWith(expect.objectContaining({ scope: "team", teamId: "team-web" }))
    expect(screen.queryByText("Por dia")).not.toBeInTheDocument()
  })

  it("quem vê tudo abre na organização, com todos os times", async () => {
    vi.mocked(api.listTeams).mockResolvedValue([
      { id: "team-api", name: "API", can: ["team:usage"] },
      { id: "team-x", name: "Sem acesso", can: ["team:view"] },
    ] as Team[])
    renderWithQuery(<UsageSection />, admin)
    const table = await screen.findByRole("table", { name: "Uso por time" })
    const names = within(table)
      .getAllByRole("rowheader")
      .map((r) => r.textContent)
    expect(names).toEqual(["Web", "Pessoal, sem time", "Times apagados"])
    expect(screen.getByText(/registrado na auditoria/)).toBeVisible()
    await user.click(screen.getByRole("combobox", { name: "Uso de" }))
    const options = await screen.findAllByRole("option")
    expect(options.map((o) => o.textContent)).toEqual(["Meu uso", "Organização", "API"])
  })

  it("mantém os números anteriores, marcados, enquanto o outro período carrega", async () => {
    renderWithQuery(<UsageSection />, ANA)
    await screen.findByText("20 vCPU·h")
    let answer = () => {}
    getUsage.mockImplementationOnce(
      (query) => new Promise((done) => (answer = () => done(report(query, { totals: nothing }))))
    )
    await choose("Período", "Mês passado")
    expect(screen.getByText("20 vCPU·h").closest("[aria-busy=true]")).not.toBeNull()
    answer()
    expect(await screen.findAllByText("Nenhum uso neste período.")).toHaveLength(2)
    expect(screen.queryByRole("button", { name: "Exportar CSV" })).not.toBeInTheDocument()
  })

  it("avisa quando não havia medição e quando faltam recursos", async () => {
    getUsage.mockImplementation(async (query) =>
      report(query, { measuredSince: new Date().toISOString(), unknownResources: true })
    )
    renderWithQuery(<UsageSection />, ANA)
    expect(await screen.findByText(/^Medindo desde .* Antes disso não há dados\.$/)).toBeVisible()
    expect(screen.getByText("vCPU·h e GB·h estão incompletos")).toBeVisible()
  })

  it("na falha, tenta de novo com os mesmos filtros", async () => {
    getUsage.mockRejectedValue(new ApiError(400, "bad_request", "período longo demais"))
    renderWithQuery(<UsageSection />, ANA)
    expect(await screen.findByRole("alert")).toHaveTextContent("período longo demais")
    await choose("Período", "Últimos 90 dias")
    await screen.findByRole("alert")
    getUsage.mockImplementation(async (query) => report(query))
    await user.click(screen.getByRole("button", { name: "Tentar de novo" }))
    expect(await screen.findByText("20 vCPU·h")).toBeVisible()
    expect(screen.getByRole("combobox", { name: "Período" })).toHaveTextContent("Últimos 90 dias")
  })

  it("volta ao próprio uso, e avisa, se o time saiu do alcance", async () => {
    getUsage.mockImplementation(async (query) => {
      if (query.scope === "team") throw new ApiError(404, "not_found", "não encontrado")
      return report(query)
    })
    renderWithQuery(<UsageSection />, maintainer)
    await screen.findByText("20 vCPU·h")
    await choose("Uso de", "Web")
    expect(await screen.findByText("Você não vê mais o uso desse time")).toBeVisible()
    expect(screen.getByRole("combobox", { name: "Uso de" })).toHaveTextContent("Meu uso")
    expect(screen.getByText("20 vCPU·h")).toBeVisible()
  })
})

describe("uso por dia", () => {
  it("as setas percorrem os dias, e a leitura diz os números", async () => {
    renderWithQuery(<UsageSection />, ANA)
    await choose("Período", "Últimos 7 dias")
    const bars = await screen.findByRole("slider", { name: "vCPU·h por dia" })
    expect(bars.querySelectorAll("[data-bar]")).toHaveLength(7)
    expect(bars).toHaveAttribute("aria-valuetext", expect.stringContaining("20 vCPU·h, 40 GB·h, 10 h ligada"))
    expect(screen.getByText("Maior uso,")).toBeVisible()
    bars.focus()
    await user.keyboard("{ArrowRight}")
    expect(bars).toHaveAttribute("aria-valuenow", "4")
    expect(bars).toHaveAttribute("aria-valuetext", expect.stringContaining(": 0 vCPU·h"))
    expect(screen.queryByText("Maior uso,")).not.toBeInTheDocument()
    await user.keyboard("{Home}{ArrowLeft}")
    expect(bars).toHaveAttribute("aria-valuenow", "1")
    await user.keyboard("{End}{ArrowRight}")
    expect(bars).toHaveAttribute("aria-valuenow", "7")
    await user.keyboard("{Tab}")
    expect(bars).not.toHaveFocus()
  })

  it("o ponteiro escolhe o dia embaixo dele, e o mouse o solta ao sair", async () => {
    renderWithQuery(<UsageSection />, ANA)
    await choose("Período", "Últimos 7 dias")
    const bars = await screen.findByRole("slider")
    vi.spyOn(bars, "getBoundingClientRect").mockReturnValue({ left: 100, width: 700 } as DOMRect)
    fireEvent(bars, new MouseEvent("pointermove", { bubbles: true, clientX: 650 }))
    expect(bars).toHaveAttribute("aria-valuenow", "6")
    fireEvent(bars, new MouseEvent("pointerdown", { bubbles: true, clientX: 900 }))
    expect(bars).toHaveAttribute("aria-valuenow", "7")
  })

  it("mostra o mesmo em tabela", async () => {
    renderWithQuery(<UsageSection />, ANA)
    await choose("Período", "Últimos 7 dias")
    await user.click(await screen.findByRole("button", { name: "Ver em tabela" }))
    const table = screen.getByRole("table", { name: "Uso por dia" })
    expect(within(table).getAllByRole("rowheader")).toHaveLength(7)
    expect(within(table).getByRole("cell", { name: "40" })).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Ver em barras" }))
    expect(screen.getByRole("slider")).toBeVisible()
  })

  it("no celular, agrupa 90 dias por semana e lista os times", async () => {
    vi.mocked(useIsMobile).mockReturnValue(true)
    renderWithQuery(<UsageSection />, admin)
    const list = await screen.findByRole("list", { name: "Uso por time" })
    expect(within(list).getAllByRole("listitem")).toHaveLength(3)
    expect(screen.getByText("Por dia")).toBeVisible()
    await choose("Período", "Últimos 90 dias")
    expect(await screen.findByText("Por semana")).toBeVisible()
    expect(screen.getByRole("slider", { name: "vCPU·h por semana" })).toHaveAttribute("aria-valuemax", "13")
    await user.click(screen.getByRole("button", { name: "Ver em tabela" }))
    expect(screen.getByRole("table", { name: "Uso por semana" })).toBeVisible()
  })
})

describe("exportar o uso", () => {
  it("baixa o período e o alcance que estão na tela", async () => {
    const file = new Blob(["grupo"], { type: "text/csv" })
    const exportUsage = vi.spyOn(api, "exportUsage").mockResolvedValue(file)
    URL.createObjectURL = vi.fn(() => "blob:uso")
    URL.revokeObjectURL = vi.fn()
    let name = ""
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      name = this.download
    })
    renderWithQuery(<UsageSection />, admin)
    await user.click(await screen.findByRole("button", { name: "Exportar CSV" }))
    await waitFor(() => expect(URL.revokeObjectURL).toHaveBeenCalledWith("blob:uso"))
    const query = exportUsage.mock.calls[0][0]
    expect(query.scope).toBe("organization")
    expect(name).toBe(`uso_${query.from}_${query.to}.csv`)
  })

  it("diz quando o arquivo não veio", async () => {
    vi.spyOn(api, "exportUsage").mockRejectedValue(new Error("sem rede"))
    renderWithQuery(<UsageSection />, admin)
    await user.click(await screen.findByRole("button", { name: "Exportar CSV" }))
    await waitFor(() =>
      expect(toast.error).toHaveBeenCalledWith("O arquivo não foi baixado", { description: "sem rede" })
    )
  })
})
