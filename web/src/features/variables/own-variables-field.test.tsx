import { useState } from "react"
import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Agent, Trigger, VariableChoice } from "@/lib/api"
import { VariablesEditor } from "@/features/settings/automation/variables-editor"
import { OWNER_CAN, renderWithQuery } from "@/test/render"
import { OwnVariablesField } from "./own-variables-field"

const { api } = vi.hoisted(() => ({
  api: {
    getPolicy: vi.fn(),
    listSecrets: vi.fn(),
    listVariables: vi.fn(),
    listTeamVariables: vi.fn(),
    listAgents: vi.fn(),
    updateTrigger: vi.fn(),
  },
}))
vi.mock("@/lib/api", () => ({ api }))

const rule = (value: boolean, origin = "organization") =>
  api.getPolicy.mockResolvedValue({ sandbox: { taskVariables: { value, origin } } })

beforeEach(() => {
  vi.clearAllMocks()
  rule(true)
  api.listSecrets.mockResolvedValue(["NPM_TOKEN"])
  api.listVariables.mockResolvedValue({
    items: [{ id: "v", name: "DEPLOY_KEY", repo: "gitlab.example.com/acme/api" }],
    limit: 50,
  })
  api.listTeamVariables.mockResolvedValue({ items: [], enabled: { value: true } })
  api.listAgents.mockResolvedValue([])
})

const changed = vi.fn()
function Harness({ start = { mode: "none" }, ...props }: { start?: VariableChoice; teamId?: string; agent?: Agent }) {
  const [value, setValue] = useState(start)
  return (
    <OwnVariablesField
      id="v"
      teamId=""
      {...props}
      value={value}
      onChange={(next) => {
        changed(next)
        setValue(next)
      }}
    />
  )
}

async function choose(option: string) {
  await userEvent.click(screen.getByRole("combobox", { name: "Suas variáveis" }))
  await userEvent.click(await screen.findByRole("option", { name: option }))
}

it("começa com nenhuma e deixa marcar pelo nome, com o repositório de cada uma", async () => {
  renderWithQuery(<Harness />)
  expect(screen.getByText(/O agente trabalha sem elas/)).toBeTruthy()
  await choose("Só as que eu escolher")
  expect(await screen.findByText("Marque ao menos uma, ou escolha Nenhuma.")).toBeTruthy()
  await userEvent.click(screen.getByRole("checkbox", { name: /DEPLOY_KEY só em gitlab.example.com/ }))
  expect(changed).toHaveBeenLastCalledWith({ mode: "named", names: ["DEPLOY_KEY"] })
  await choose("Todas")
  expect(changed).toHaveBeenLastCalledWith({ mode: "all", names: undefined })
})

it("mostra a escolhida que ficou sem valor", async () => {
  renderWithQuery(<Harness start={{ mode: "named", names: ["APAGADA"] }} />)
  expect(await screen.findByRole("checkbox", { name: "APAGADA sem valor salvo" })).toBeChecked()
})

it("avisa da chave do agente que ficaria de fora, e a inclui", async () => {
  renderWithQuery(<Harness agent={{ name: "Acme", env: ["ACME_KEY"] } as Agent} />)
  expect(screen.getByText("ACME_KEY")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Incluir só ela" }))
  expect(changed).toHaveBeenCalledWith({ mode: "named", names: ["ACME_KEY"] })
  expect(screen.queryByRole("button", { name: "Incluir só ela" })).toBeNull()
})

it.each([
  [true, /As variáveis do time vão junto/],
  [false, /As variáveis do time não vão/],
])("diz o que acontece com as do time: %s", async (value, text) => {
  api.listTeamVariables.mockResolvedValue({ items: [{ id: "t" }], enabled: { value } })
  renderWithQuery(<Harness teamId="web" />)
  expect(await screen.findByText(text)).toBeTruthy()
})

it("com a regra fechada, só dá para escolher nenhuma", async () => {
  rule(false, "team")
  renderWithQuery(<Harness start={{ mode: "all" }} />)
  expect(await screen.findByText(/As regras de segurança do time não deixam/)).toBeTruthy()
  await userEvent.click(screen.getByRole("combobox", { name: "Suas variáveis" }))
  expect(await screen.findByRole("option", { name: /^Todas/ })).toHaveAttribute("aria-disabled", "true")
})

const trigger = {
  id: "trg-1",
  provider: "gitlab",
  repoUrl: "https://gitlab.com/g/p",
  can: OWNER_CAN.trigger,
  variablesMode: "all",
  variables: { mode: "all", unreviewed: true },
} as Trigger

it("o gatilho que recebe todas sugere revisar, e fechar salva", async () => {
  api.updateTrigger.mockResolvedValue(trigger)
  renderWithQuery(<VariablesEditor trigger={trigger} />)
  await userEvent.click(screen.getByRole("button", { name: /^Revisar: recebe todas as suas variáveis/ }))
  expect(await screen.findByRole("button", { name: "Salvar" })).toBeDisabled()
  await choose("Nenhuma")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { variables: { mode: "none", names: undefined } })
  )
})

it("quem quer todas confirma, e a marca some", async () => {
  api.updateTrigger.mockResolvedValue(trigger)
  const { unmount } = renderWithQuery(<VariablesEditor trigger={trigger} />)
  await userEvent.click(screen.getByRole("button", { name: /^Revisar/ }))
  await userEvent.click(await screen.findByRole("button", { name: "Manter todas" }))
  expect(screen.getByRole("combobox", { name: "Suas variáveis" })).toHaveFocus()
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { variables: { mode: "all" } }))
  unmount()
  renderWithQuery(<VariablesEditor trigger={{ ...trigger, variables: { mode: "all" } }} />)
  expect(screen.getByRole("button", { name: /^Recebe todas as suas variáveis/ })).toBeTruthy()
})

it("quem não é dono só lê", () => {
  renderWithQuery(<VariablesEditor trigger={{ ...trigger, can: ["trigger:edit"], variables: undefined }} />)
  expect(screen.getByText("Recebe todas as variáveis do dono")).toBeTruthy()
  expect(screen.queryByRole("button")).toBeNull()
})
