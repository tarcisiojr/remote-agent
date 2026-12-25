import { expect, it } from "vitest"

import type { WorkLink } from "./api"
import { activityLabel, linkLabel, webUrl } from "./work"

const link = (kind: WorkLink["kind"], source: string) => linkLabel({ kind, source } as WorkLink)

it("nomeia vínculos de qualquer ferramenta", () => {
  expect(link("change", "gitlab")).toBe("MR · GitLab")
  expect(link("change", "github")).toBe("PR · GitHub")
  expect(link("change", "Gerrit")).toBe("Mudança · Gerrit")
  expect(link("issue", "Jira")).toBe("Issue · Jira")
  expect(link("alert", "grafana")).toBe("Alerta · Grafana")
  expect(link("schedule", "schedule")).toBe("Tarefa agendada")
  expect(link("document", "")).toBe("Documento")
})

it("só abre endereços http(s)", () => {
  expect(webUrl("https://x/1")).toBe("https://x/1")
  expect(webUrl("javascript:alert(1)")).toBeNull()
  expect(webUrl("")).toBeNull()
})

it("conta a atividade; ações novas usam o texto da auditoria", () => {
  expect(activityLabel("git.push")).toBe("Código enviado ao repositório")
  expect(activityLabel("blueprint.reject")).toBe("recusou a proposta de blueprint de")
  expect(activityLabel("sandbox.web_editor_end")).toBe("Editor no navegador encerrado")
  expect(activityLabel("agent.ask")).toBe("Pergunta do agente")
  expect(activityLabel("nova.acao")).toBe("nova.acao")
})
