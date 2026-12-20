import { SCM, type ScmProvider } from "./scm"

/** Ferramentas que enviam eventos por webhook, além do GitLab e do GitHub. */
export type ToolSource = "grafana" | "datadog" | "custom"

export type TriggerSource = ScmProvider | ToolSource

const TOOLS: Record<ToolSource, string> = {
  grafana: "Grafana",
  datadog: "Datadog",
  custom: "Outra ferramenta",
}

export function isTool(source: TriggerSource): source is ToolSource {
  return source in TOOLS
}

export function sourceName(source: TriggerSource): string {
  return isTool(source) ? TOOLS[source] : SCM[source].name
}

/** Corpo a colar no webhook do Datadog: sem ele, faltam o ciclo do alerta e o link. */
export const DATADOG_PAYLOAD = JSON.stringify(
  {
    id: "$ID",
    cycle: "$ALERT_CYCLE_KEY",
    transition: "$ALERT_TRANSITION",
    title: "$EVENT_TITLE",
    message: "$TEXT_ONLY_MSG",
    link: "$LINK",
    tags: "$TAGS",
  },
  null,
  2
)

export function authHeader(secret: string): string {
  return JSON.stringify({ Authorization: `Bearer ${secret}` })
}

/** Comando para testar um gatilho de qualquer ferramenta. */
export function curlExample(url: string, secret: string): string {
  return [
    `curl -X POST '${url}'`,
    `-H 'Authorization: Bearer ${secret}'`,
    `-d '{"id":"teste-1","title":"Evento de teste"}'`,
  ].join(" ")
}
