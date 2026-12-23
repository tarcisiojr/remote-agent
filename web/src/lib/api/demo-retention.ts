import { ApiError, type PlatformApi, type Retention } from "./types"

type RetentionApi = Pick<PlatformApi, "getRetention" | "previewRetention" | "setRetention">

const DEFAULTS: Retention = { auditDays: 0, taskDays: 0, usageDays: 400, revision: 0 }
const MIN = { auditMinDays: 180, taskMinDays: 7, usageMinDays: 93 }
const KEYS = ["auditDays", "taskDays", "usageDays"] as const

/** Os prazos da demonstração, em memória, com três anos de registros inventados. */
export function demoRetention(): RetentionApi {
  let current = DEFAULTS
  const older = (days: number, perDay: number) => (days ? Math.max(0, 1095 - days) * perDay : 0)
  const shortens = (next: Retention) => KEYS.some((k) => next[k] && (!current[k] || next[k] < current[k]))
  return {
    async getRetention() {
      return { retention: { ...current }, defaults: { ...DEFAULTS }, ...MIN }
    },
    async previewRetention(next) {
      return {
        audit: older(next.auditDays, 21),
        tasks: older(next.taskDays, 2),
        usage: next.usageDays && next.usageDays < 400 ? (400 - next.usageDays) * 9 : 0,
        shortens: shortens(next),
      }
    },
    async setRetention(next, confirm) {
      if (next.revision !== current.revision) throw new ApiError(409, "conflict", "outra pessoa mudou os prazos")
      if (shortens(next) && !confirm) throw new ApiError(422, "validation_failed", "confirme o prazo menor")
      current = { ...next, revision: current.revision + 1 }
    },
  }
}
