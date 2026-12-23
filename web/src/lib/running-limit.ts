import type { ApiError } from "./api"

export interface RunningLimit {
  /** As ligadas que a pessoa pode suspender para abrir a vaga. */
  sandboxes: ApiError["sandboxes"]
  /** O limite é o do time, e não o da pessoa. */
  team: boolean
}

/** O que ocupa as vagas, se a recusa foi pelo limite de ligadas; senão, null. */
export function runningLimit(err: unknown): RunningLimit | null {
  const { code, sandboxes = [] } = (err ?? {}) as Partial<ApiError>
  return code === "running_limit" || code === "team_running_limit"
    ? { sandboxes, team: code === "team_running_limit" }
    : null
}
