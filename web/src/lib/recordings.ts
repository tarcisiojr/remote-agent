import type { RecordingEnd, RecordingPolicy, RecordingRules, Setting } from "./api/types"
import { HOUR, MINUTE } from "./duration"

const MB = 1 << 20

/** O que vale numa instalação nova; os prazos e tamanhos são os do control plane. */
export const RECORDING_FACTORY = {
  enabled: false,
  keepDays: 30,
  sessionMB: 20,
  personMB: 200,
} as const satisfies Record<keyof RecordingRules, boolean | number>

/** Junta a organização e o time como o control plane: o time só desliga e diminui. */
export function effectiveRecording(organization: RecordingRules = {}, team: RecordingRules = {}): RecordingPolicy {
  const chosen = <T>(factory: T, value?: T): Setting<T> =>
    value === undefined ? { value: factory, origin: "installation" } : { value, origin: "organization" }
  const limit = (key: "keepDays" | "sessionMB" | "personMB"): Setting<number> => {
    const above = chosen<number>(RECORDING_FACTORY[key], organization[key])
    const own = team[key]
    return own !== undefined && own < above.value ? { value: own, origin: "team" } : above
  }
  const enabled = chosen<boolean>(RECORDING_FACTORY.enabled, organization.enabled)
  return {
    enabled: enabled.value && team.enabled === false ? { value: false, origin: "team" } : enabled,
    keepDays: limit("keepDays"),
    sessionMB: limit("sessionMB"),
    personMB: limit("personMB"),
  }
}

/** Por que uma gravação parou, para a dona dela. */
export const RECORDING_ENDS: Record<RecordingEnd, string> = {
  stopped: "Você parou a gravação.",
  session_ended: "A sessão acabou.",
  session_full: "A gravação chegou ao tamanho máximo.",
  person_full: "Suas gravações ocupam todo o espaço que você pode usar.",
  platform_full: "O espaço da plataforma para gravações acabou.",
  not_allowed: "A regra da organização ou do time mudou, ou a sandbox mudou de time.",
  too_many_secrets: "Os valores das suas variáveis são grandes demais para apagar da gravação.",
  lost: "A plataforma perdeu o contato com a sessão ou com o que protege a gravação.",
}

/** Um tempo como num relógio: 65 vira "1:05", e 3725, "1:02:05". */
export function clockText(seconds: number): string {
  const total = Math.max(0, Math.floor(seconds))
  const two = (n: number) => String(n).padStart(2, "0")
  const h = Math.floor(total / HOUR)
  const m = Math.floor((total % HOUR) / MINUTE)
  return h > 0 ? `${h}:${two(m)}:${two(total % MINUTE)}` : `${m}:${two(total % MINUTE)}`
}

const SIZE = new Intl.NumberFormat("pt-BR", { maximumFractionDigits: 1 })

/** O tamanho de uma gravação, que quase sempre é menor que 1 MB. */
export const sizeText = (bytes: number) =>
  bytes >= MB ? `${SIZE.format(bytes / MB)} MB` : `${Math.max(1, Math.round(bytes / 1024))} KB`
