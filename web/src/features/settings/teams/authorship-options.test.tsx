import { render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, it, vi } from "vitest"

import type { Authorship } from "@/lib/api"
import { OrganizationAuthorship, TeamAuthorship } from "./authorship-options"

const FOOTER = "Agente: Claude Code (autônomo), acionado por uma issue, autorizado por Ana Lima."
const preview = () => within(screen.getByRole("region", { name: "Prévia" }))

function openOrganization(authorship?: Authorship) {
  const onChange = vi.fn()
  render(<OrganizationAuthorship authorship={authorship} disabled={false} onChange={onChange} />)
  return onChange
}

function openTeam(organization?: Authorship, team?: Authorship) {
  const onChange = vi.fn()
  render(<TeamAuthorship organization={organization} team={team} disabled={false} onChange={onChange} />)
  return onChange
}

it("a organização começa com tudo ligado e desliga cada parte", async () => {
  const onChange = openOrganization({ label: "agente" })
  expect(preview().getAllByText(FOOTER)).toHaveLength(2)
  expect(preview().getByText(/Agent-Mode: autonomous/)).toBeTruthy()
  expect(preview().getByText("Acompanhar a sessão do agente")).toBeTruthy()
  await userEvent.click(screen.getByRole("switch", { name: "Nos commits" }))
  expect(onChange).toHaveBeenLastCalledWith({ label: "agente", commit: false })
  await userEvent.click(screen.getByRole("switch", { name: "Cada time pode mudar" }))
  expect(onChange).toHaveBeenLastCalledWith({ label: "agente", teamsChange: true })
})

it("a prévia segue as opções e o modo", async () => {
  openOrganization({ commit: false, mergeRequest: false, sessionLink: false, label: "agente" })
  expect(preview().queryByText(/Agent-Mode/)).toBeNull()
  expect(preview().queryByText("Acompanhar a sessão do agente")).toBeNull()
  expect(preview().getAllByText(FOOTER)).toHaveLength(1)
  expect(preview().getByText("agente")).toBeTruthy()
  await userEvent.click(preview().getByRole("button", { name: "Com a pessoa" }))
  expect(preview().getByText("Agente: Claude Code (assistido), em sessão aberta pela pessoa.")).toBeTruthy()
})

it("salva a label com Enter e recusa a vírgula", async () => {
  const onChange = openOrganization()
  const field = screen.getByLabelText("Label nos MRs e PRs")
  await userEvent.type(field, "a,b{Enter}")
  expect(screen.getByRole("alert")).toHaveTextContent("A label não pode ter vírgula.")
  expect(onChange).not.toHaveBeenCalled()
  await userEvent.clear(field)
  await userEvent.type(field, " feito por agente {Enter}")
  expect(onChange).toHaveBeenCalledWith({ label: "feito por agente" })
})

it("o time só escolhe quando a organização deixa", async () => {
  openTeam({ comment: false }, { comment: true })
  expect(screen.getByText(/que não deixa cada time mudar/)).toBeTruthy()
  expect(screen.queryByRole("combobox")).toBeNull()
  expect(preview().getAllByText(FOOTER)).toHaveLength(1)
})

it("o time herda, muda e volta a herdar", async () => {
  const onChange = openTeam({ comment: false, label: "agente", teamsChange: true }, { commit: false, label: "" })
  const comment = screen.getByRole("combobox", { name: "Nos comentários" })
  expect(comment).toHaveTextContent("Da organização (desligado)")
  await userEvent.click(comment)
  await userEvent.click(await screen.findByRole("option", { name: "Ligado" }))
  expect(onChange).toHaveBeenLastCalledWith({ commit: false, label: "", comment: true })
  await userEvent.click(screen.getByRole("combobox", { name: "Nos commits" }))
  await userEvent.click(await screen.findByRole("option", { name: "Da organização (ligado)" }))
  expect(onChange).toHaveBeenLastCalledWith({ commit: undefined, label: "" })
  await userEvent.click(screen.getByRole("button", { name: "Usar a da organização" }))
  expect(onChange).toHaveBeenLastCalledWith({ commit: false, label: undefined })
})
