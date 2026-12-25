import type { WorkLink } from "./api"
import { auditLabel } from "./audit"
import { sourceName, type TriggerSource } from "./trigger-source"

const KIND: Record<WorkLink["kind"], string> = {
  issue: "Issue",
  change: "Mudança",
  alert: "Alerta",
  schedule: "Tarefa agendada",
  document: "Documento",
  link: "Link",
}

const KNOWN: TriggerSource[] = ["gitlab", "github", "grafana", "datadog", "custom"]

/** O que é e de onde veio: "Issue · Jira". A fonte pode ser qualquer ferramenta. */
export function linkLabel(link: WorkLink): string {
  if (link.kind === "schedule") return KIND.schedule
  const known = KNOWN.find((s) => s === link.source)
  let kind = KIND[link.kind]
  if (link.kind === "change" && link.source === "gitlab") kind = "MR"
  if (link.kind === "change" && link.source === "github") kind = "PR"
  const source = known ? sourceName(known) : link.source
  return source ? `${kind} · ${source}` : kind
}

export const LINK_STATE: Record<WorkLink["state"], string> = {
  "": "",
  open: "aberto",
  merged: "aceito",
  closed: "fechado",
}

/** Endereço seguro para abrir; os que não são http(s) não viram link. */
export function webUrl(url: string): string | null {
  return /^https?:\/\//i.test(url) ? url : null
}

const ACTIVITY: Record<string, string> = {
  "sandbox.create": "Sandbox criada",
  "sandbox.claim": "Tarefa começou numa sandbox de reserva",
  "sandbox.suspend": "Sandbox suspensa",
  "sandbox.suspend_idle": "Sandbox suspensa por inatividade",
  "sandbox.suspend_access": "Sandbox suspensa por uma credencial reutilizada",
  "sandbox.suspend_done": "Sandbox suspensa com a tarefa concluída",
  "sandbox.resume": "Sandbox retomada",
  "sandbox.profile": "Perfil aplicado",
  "sandbox.profile_failed": "Perfil não aplicado",
  "sandbox.rename": "Título alterado",
  "session.create": "Sessão aberta",
  "session.create_by_agent": "Sessão aberta pelo agente",
  "session.kill": "Sessão encerrada",
  "attachment.upload": "Anexo enviado",
  "git.push": "Código enviado ao repositório",
  "merge_request.create": "MR aberto",
  "pull_request.create": "PR aberto",
  "task.start": "Tarefa iniciada",
  "task.comment": "Agente comentou na issue",
  "task.issue": "Agente mudou a issue",
  "task.instruction": "Instrução recebida",
  "task.done": "Tarefa concluída",
  "task.rejected": "MR ou PR recusado",
  "schedule.create": "Tarefa agendada",
  "schedule.update": "Agendamento alterado",
  "schedule.run": "Execução iniciada",
  "blueprint.propose": "Agente propôs um blueprint",
  "sandbox.handoff": "Trabalho oferecido a outra pessoa",
  "sandbox.handoff_accept": "Trabalho passado adiante",
  "sandbox.handoff_refuse": "Trabalho passado adiante recusado",
  "sandbox.handoff_cancel": "Oferta do trabalho cancelada",
  "sandbox.handoff_end": "Oferta do trabalho encerrada",
  "sandbox.preview": "Porta aberta no navegador",
  "sandbox.editor_open": "Editor da máquina ligado",
  "sandbox.editor_end": "Editor da máquina desligado",
  "sandbox.web_editor_open": "Editor aberto no navegador",
  "sandbox.web_editor_end": "Editor no navegador encerrado",
  "agent.progress": "Andamento",
  "agent.ask": "Pergunta do agente",
  "agent.secret_request": "Variável pedida pelo agente",
}

/** Um registro da auditoria, contado do ponto de vista da sessão. */
export function activityLabel(action: string): string {
  return ACTIVITY[action] ?? auditLabel(action)
}
