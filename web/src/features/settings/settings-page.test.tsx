import { screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, it, vi } from "vitest"

import { ADMIN_CAN, renderWithQuery } from "@/test/render"
import { SettingsPage } from "./settings-page"

const admin = { can: ADMIN_CAN, local: true }
// As seções têm testes próprios; aqui só importa qual aparece.
vi.mock("./connections/connections-section", () => ({ ConnectionsSection: () => <p>seção connections</p> }))
vi.mock("./secrets-section", () => ({ SecretsSection: () => <p>seção secrets</p> }))
vi.mock("./blueprints-section", () => ({ BlueprintsSection: () => <p>seção blueprints</p> }))
vi.mock("./automation/automation-section", () => ({ AutomationSection: () => <p>seção automation</p> }))
vi.mock("./memory-section", () => ({ MemorySection: () => <p>seção memory</p> }))
vi.mock("./password-section", () => ({ PasswordSection: () => <p>seção password</p> }))
vi.mock("./access-section", () => ({ AccessSection: () => <p>seção access</p> }))
vi.mock("./teams-section", () => ({ TeamsSection: () => <p>seção teams</p> }))
vi.mock("./security/security-section", () => ({ SecuritySection: () => <p>seção security</p> }))
vi.mock("./limits-section", () => ({ LimitsSection: () => <p>seção limits</p> }))
vi.mock("./network/network-section", () => ({ NetworkSection: () => <p>seção network</p> }))
vi.mock("./themes-section", () => ({ ThemesSection: () => <p>seção theme</p> }))
vi.mock("./audit-section", () => ({ AuditSection: () => <p>seção audit</p> }))
vi.mock("./usage/usage-section", () => ({ UsageSection: () => <p>seção usage</p> }))

const sections = [
  "connections",
  "secrets",
  "blueprints",
  "automation",
  "memory",
  "password",
  "access",
  "teams",
  "security",
  "limits",
  "network",
  "theme",
  "audit",
  "usage",
] as const

it("mostra cada seção e troca pelo menu lateral", async () => {
  const onChange = vi.fn()
  for (const s of sections) {
    const view = renderWithQuery(
      <SettingsPage section={s} onSectionChange={onChange} onOpenSession={vi.fn()} onShowSandbox={vi.fn()} />,
      admin
    )
    expect(screen.getByText(`seção ${s}`)).toBeTruthy()
    view.unmount()
  }
  renderWithQuery(
    <SettingsPage section="connections" onSectionChange={onChange} onOpenSession={vi.fn()} onShowSandbox={vi.fn()} />,
    admin
  )
  const nav = screen.getByRole("navigation", { name: "Seções das configurações" })
  expect(nav.querySelector('[aria-current="page"]')?.textContent).toBe("Contas de código")
  await userEvent.click(screen.getByRole("button", { name: "Rede" }))
  expect(onChange).toHaveBeenCalledWith("network")
})

it("troca de seção pelo seletor e esconde as de administrador", async () => {
  const onChange = vi.fn()
  renderWithQuery(
    <SettingsPage section="audit" onSectionChange={onChange} onOpenSession={vi.fn()} onShowSandbox={vi.fn()} />
  )
  expect(screen.queryByText("seção audit")).toBeNull()
  expect(screen.queryByRole("button", { name: "Rede" })).toBeNull()
  await userEvent.click(screen.getByRole("combobox", { name: "Seção das configurações" }))
  await userEvent.click(await screen.findByRole("option", { name: "Memória" }))
  expect(onChange).toHaveBeenCalledWith("memory")
})
