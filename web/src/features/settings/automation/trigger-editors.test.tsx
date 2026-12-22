import { screen, waitFor, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import type { Trigger } from "@/lib/api"
import { OWNER_CAN, renderWithQuery } from "@/test/render"
import { ListenEditor } from "../listen-field"
import { AllowedUsersEditor, InstructionsEditor, InstructionsField, TaskAgentEditor } from "./trigger-fields"

const { api, toast } = vi.hoisted(() => ({
  api: { updateTrigger: vi.fn(), listAgents: vi.fn() },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const trigger = {
  id: "trg-1",
  provider: "github",
  name: "",
  ownerId: "ana",
  can: OWNER_CAN.trigger,
  repoUrl: "https://github.com/dono/api",
  label: "agent",
  blueprint: "auto",
  permissionMode: "bypassPermissions",
  allowedUsers: ["bia"],
  instructions: "Responda no PR",
  listen: "task",
  mention: "",
  lastEvent: "",
  lastEventAt: null,
  webhookUrl: "",
  createdAt: "",
} as unknown as Trigger

beforeEach(() => {
  vi.clearAllMocks()
  api.updateTrigger.mockResolvedValue(trigger)
  api.listAgents.mockResolvedValue([
    { id: "claude", name: "Claude Code", prompt: "argument", enabled: true, default: true, custom: false },
    { id: "opencode", name: "OpenCode", prompt: "option", enabled: true, default: false, custom: false },
  ])
})

it("troca o agente do gatilho", async () => {
  renderWithQuery(<TaskAgentEditor trigger={{ ...trigger, agent: "sumiu" }} />)
  await userEvent.click(await screen.findByRole("button", { name: /^sumiu: trocar o agente/ }))
  expect(await screen.findByText(/As próximas tarefas falham/)).toBeTruthy()
  await userEvent.click(screen.getByRole("combobox", { name: "Agente" }))
  await userEvent.click(await screen.findByRole("option", { name: "Claude Code" }))
  expect(screen.getByText("Retoma a conversa da tarefa a cada comentário novo.")).toBeTruthy()
  await userEvent.click(screen.getByRole("combobox", { name: "Agente" }))
  await userEvent.click(await screen.findByRole("option", { name: "OpenCode" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { agent: "opencode", warm: 0 }))
  await waitFor(() => expect(screen.queryByRole("combobox", { name: "Agente" })).toBeNull())
})

it("liga as sandboxes de reserva do gatilho", async () => {
  renderWithQuery(<TaskAgentEditor trigger={{ ...trigger, warm: 1 }} />)
  await userEvent.click(await screen.findByRole("button", { name: /· 1 de reserva: trocar o agente/ }))
  const group = screen.getByRole("group", { name: "Sandboxes de reserva" })
  expect(within(group).getByRole("button", { name: "1", pressed: true })).toBeTruthy()
  await userEvent.click(within(group).getByRole("button", { name: "2" }))
  // Clicar de novo no escolhido não deixa o campo vazio.
  await userEvent.click(within(group).getByRole("button", { name: "2" }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { agent: "", warm: 2 }))
})

it("avisa quando não consegue trocar o agente", async () => {
  api.updateTrigger.mockRejectedValue(new Error("fora da homologação"))
  renderWithQuery(<TaskAgentEditor trigger={trigger} />)
  await userEvent.click(await screen.findByRole("button", { name: /trocar o agente/ }))
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(toast.error).toHaveBeenCalledWith("Não foi possível trocar o agente", { description: "fora da homologação" })
  )
})

it("muda as instruções do gatilho", async () => {
  renderWithQuery(<InstructionsEditor trigger={trigger} />)
  await userEvent.click(screen.getByRole("button", { name: /Instruções do gatilho de/ }))
  const text = await screen.findByLabelText("Instruções para o agente")
  expect((text as HTMLTextAreaElement).value).toBe("Responda no PR")
  await userEvent.type(text, " e teste")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() =>
    expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { instructions: "Responda no PR e teste" })
  )
  await waitFor(() => expect(screen.queryByLabelText("Instruções para o agente")).toBeNull())
})

it("explica as instruções de cada origem", () => {
  const { rerender } = renderWithQuery(<InstructionsField id="i" tool="custom" value="" onChange={() => {}} />)
  expect(screen.getByText(/Obrigatórias/)).toBeTruthy()
  rerender(<InstructionsField id="i" tool="grafana" value="" onChange={() => {}} />)
  expect(screen.getByText(/Valem mais que os passos padrão: investigar/)).toBeTruthy()
})

it("muda quem aciona e avisa a falha", async () => {
  api.updateTrigger.mockRejectedValueOnce(new Error("falhou"))
  renderWithQuery(<AllowedUsersEditor trigger={trigger} provider="github" />)
  await userEvent.click(screen.getByRole("button", { name: /Dono e mais 1/ }))
  const users = await screen.findByLabelText("Quem mais pode acionar")
  await userEvent.type(users, ", caio")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.updateTrigger).toHaveBeenLastCalledWith("trg-1", { allowedUsers: ["bia", "caio"] }))
})

it("troca o que chega ao agente por uma marca", async () => {
  renderWithQuery(<ListenEditor trigger={trigger} title="dono/api" />)
  await userEvent.click(screen.getByRole("button", { name: "O que chega ao agente em dono/api" }))
  await userEvent.click(await screen.findByRole("combobox", { name: "O que chega ao agente" }))
  await userEvent.click(await screen.findByRole("option", { name: "Só comentários com uma marca" }))
  const mark = screen.getByLabelText("Marca")
  expect((mark as HTMLInputElement).value).toBe("/agent")
  await userEvent.clear(mark)
  await userEvent.type(mark, "@robo ")
  await userEvent.click(screen.getByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(api.updateTrigger).toHaveBeenCalledWith("trg-1", { listen: "mention", mention: "@robo" }))
})

it("avisa quando não consegue mudar o que chega ao agente", async () => {
  api.updateTrigger.mockRejectedValue(new Error("falhou"))
  renderWithQuery(<ListenEditor trigger={{ ...trigger, listen: "all" }} title="dono/api" />)
  expect(screen.getByText("Recebe tudo e decide se age")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "O que chega ao agente em dono/api" }))
  await userEvent.click(await screen.findByRole("button", { name: "Salvar" }))
  await waitFor(() => expect(toast.error).toHaveBeenCalled())
})
