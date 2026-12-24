import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, it, vi } from "vitest"

import type { Sharing } from "@/lib/api"
import { OrganizationSharing, TeamSharing } from "./sharing-options"

const choose = async (field: string, option: string) => {
  await userEvent.click(screen.getByLabelText(field))
  await userEvent.click(await screen.findByRole("option", { name: option }))
}

function openTeam(organization?: Sharing, team?: Sharing) {
  const onChange = vi.fn()
  render(<TeamSharing organization={organization} team={team} disabled={false} onChange={onChange} />)
  return onChange
}

it("a organização começa com acompanhar ligado, só no time e por um dia", async () => {
  const onChange = vi.fn()
  render(<OrganizationSharing disabled={false} onChange={onChange} />)
  expect(screen.getByRole("switch", { name: "Convidar para acompanhar" })).toBeChecked()
  expect(screen.getByRole("switch", { name: "Convidar quem é de fora do time" })).not.toBeChecked()
  expect(screen.getByLabelText("Prazo máximo do convite")).toHaveTextContent("1 dia")
  await userEvent.click(screen.getByRole("switch", { name: "Convidar quem é de fora do time" }))
  expect(onChange).toHaveBeenLastCalledWith({ outsideTeam: true })
  await choose("Prazo máximo do convite", "7 dias")
  expect(onChange).toHaveBeenLastCalledWith({ maxSeconds: 604800 })
  await userEvent.click(screen.getByRole("switch", { name: "Deixar sugerir" }))
  expect(onChange).toHaveBeenLastCalledWith({ suggest: false })
  await userEvent.click(screen.getByRole("switch", { name: "Convidar para acompanhar" }))
  expect(onChange).toHaveBeenLastCalledWith({ watch: false })
})

it("desligado na organização, nem ela nem o time têm o que escolher", () => {
  render(<OrganizationSharing sharing={{ watch: false }} disabled={false} onChange={vi.fn()} />)
  expect(screen.queryByRole("switch", { name: "Deixar sugerir" })).toBeNull()
  // Passar adiante não depende de compartilhar.
  expect(screen.getByRole("switch", { name: "Deixar passar o trabalho adiante" })).toBeChecked()
  openTeam({ watch: false, handoff: false }, { watch: true })
  expect(screen.getByText(/A organização não deixa compartilhar sessões\..*não deixa passar o trabalho/)).toBeTruthy()
  expect(screen.queryByRole("combobox")).toBeNull()
})

it("o time só desliga e encurta, e volta a herdar", async () => {
  const onChange = openTeam({ outsideTeam: true, maxSeconds: 7200 }, { maxSeconds: 2400 })
  await userEvent.click(screen.getByLabelText("Prazo máximo do convite"))
  expect((await screen.findAllByRole("option")).map((o) => o.textContent)).toEqual([
    "Da organização (2 horas)",
    "30 minutos",
    "40 minutos",
    "1 hora",
  ])
  await userEvent.click(screen.getByRole("option", { name: "Da organização (2 horas)" }))
  expect(onChange).toHaveBeenLastCalledWith({ maxSeconds: undefined })
  await choose("Convidar quem é de fora do time", "Desligado")
  expect(onChange).toHaveBeenLastCalledWith({ maxSeconds: 2400, outsideTeam: false })
  await choose("Deixar sugerir", "Desligado")
  expect(onChange).toHaveBeenLastCalledWith({ maxSeconds: 2400, suggest: false })
})

it("desligado no time, só resta religar", async () => {
  const onChange = openTeam({}, { watch: false })
  expect(screen.queryByLabelText("Prazo máximo do convite")).toBeNull()
  await choose("Convidar para acompanhar", "Da organização (ligado)")
  expect(onChange).toHaveBeenLastCalledWith({ watch: undefined })
})

it("sem sugerir na organização, o time não escolhe", () => {
  openTeam({ suggest: false })
  expect(screen.getByLabelText("Convidar para acompanhar")).toBeTruthy()
  expect(screen.queryByLabelText("Deixar sugerir")).toBeNull()
})

it("passar adiante tem a escolha dele, na organização e no time", async () => {
  const onOrganization = vi.fn()
  const { unmount } = render(
    <OrganizationSharing sharing={{ watch: false }} disabled={false} onChange={onOrganization} />
  )
  await userEvent.click(screen.getByRole("switch", { name: "Deixar passar o trabalho adiante" }))
  expect(onOrganization).toHaveBeenLastCalledWith({ watch: false, handoff: false })
  unmount()
  const onChange = openTeam({ watch: false, outsideTeam: true })
  expect(screen.getByLabelText("Convidar quem é de fora do time")).toBeTruthy()
  await choose("Deixar passar o trabalho adiante", "Desligado")
  expect(onChange).toHaveBeenLastCalledWith({ handoff: false })
})

it("a conversa pelo chat vem desligada, não depende de convites, e o time só a fecha", async () => {
  const onOrganization = vi.fn()
  const { unmount } = render(
    <OrganizationSharing sharing={{ watch: false }} disabled={false} onChange={onOrganization} />
  )
  const chat = screen.getByRole("switch", { name: "Deixar conversar pelo chat" })
  expect(chat).not.toBeChecked()
  await userEvent.click(chat)
  expect(onOrganization).toHaveBeenLastCalledWith({ watch: false, chatContent: true })
  unmount()

  const closed = render(<TeamSharing organization={{}} team={{}} disabled={false} onChange={vi.fn()} />)
  expect(screen.queryByLabelText("Deixar conversar pelo chat")).toBeNull()
  closed.unmount()
  const onChange = openTeam({ watch: false, chatContent: true })
  await choose("Deixar conversar pelo chat", "Desligado")
  expect(onChange).toHaveBeenLastCalledWith({ chatContent: false })
})

it("dar o controle vem desligado, e o time só o fecha ou encurta", async () => {
  const onOrganization = vi.fn()
  const { unmount } = render(<OrganizationSharing disabled={false} onChange={onOrganization} />)
  const drive = screen.getByRole("switch", { name: "Deixar dar o controle" })
  expect(drive).not.toBeChecked()
  expect(screen.queryByLabelText("Prazo máximo do controle")).toBeNull()
  await userEvent.click(drive)
  expect(onOrganization).toHaveBeenLastCalledWith({ drive: true })
  unmount()

  openTeam()
  expect(screen.queryByLabelText("Deixar dar o controle")).toBeNull()

  const opened = render(<OrganizationSharing sharing={{ drive: true }} disabled={false} onChange={onOrganization} />)
  await choose("Prazo máximo do controle", "1 hora")
  expect(onOrganization).toHaveBeenLastCalledWith({ drive: true, driveSeconds: 3600 })
  await choose("Espera pelo dono ausente", "10 minutos")
  expect(onOrganization).toHaveBeenLastCalledWith({ drive: true, driveIdleSeconds: 600 })
  opened.unmount()

  const onChange = openTeam({ drive: true })
  await choose("Prazo máximo do controle", "5 minutos")
  expect(onChange).toHaveBeenLastCalledWith({ driveSeconds: 300 })
  await choose("Espera pelo dono ausente", "3 minutos")
  expect(onChange).toHaveBeenLastCalledWith({ driveIdleSeconds: 180 })
  await choose("Deixar dar o controle", "Desligado")
  expect(onChange).toHaveBeenLastCalledWith({ drive: false })
})

it("mudanças vêm ligadas e anexos, desligados; o time só desliga", async () => {
  const onChange = vi.fn()
  render(<OrganizationSharing disabled={false} onChange={onChange} />)
  expect(screen.getByRole("switch", { name: "Deixar mostrar as mudanças" })).toBeChecked()
  expect(screen.getByRole("switch", { name: "Deixar mostrar os anexos" })).not.toBeChecked()
  await userEvent.click(screen.getByRole("switch", { name: "Deixar mostrar os anexos" }))
  expect(onChange).toHaveBeenLastCalledWith({ attachments: true })
  await userEvent.click(screen.getByRole("switch", { name: "Deixar mostrar as mudanças" }))
  expect(onChange).toHaveBeenLastCalledWith({ changes: false })
})

it("o time não vê o que a organização não oferece", async () => {
  const onChange = openTeam()
  expect(screen.queryByLabelText("Deixar mostrar os anexos")).toBeNull()
  await choose("Deixar mostrar as mudanças", "Desligado")
  expect(onChange).toHaveBeenLastCalledWith({ changes: false })
})

it("abrir o preview vem desligado, e o time só o fecha", async () => {
  const onOrganization = vi.fn()
  const { unmount } = render(<OrganizationSharing disabled={false} onChange={onOrganization} />)
  const preview = screen.getByRole("switch", { name: "Deixar abrir o preview" })
  expect(preview).not.toBeChecked()
  expect(screen.getByText(/age nela como o dono agiria/)).toBeTruthy()
  await userEvent.click(preview)
  expect(onOrganization).toHaveBeenLastCalledWith({ preview: true })
  unmount()
  openTeam().mockClear()
  expect(screen.queryByLabelText("Deixar abrir o preview")).toBeNull()
  const onChange = openTeam({ preview: true })
  await choose("Deixar abrir o preview", "Desligado")
  expect(onChange).toHaveBeenLastCalledWith({ preview: false })
})
