import type { ApiError } from "./api"

/** As sandboxes que ocupam as vagas, se a recusa foi pelo limite de ligadas; senão, null. */
export function runningLimit(err: unknown): ApiError["sandboxes"] | null {
  const { code, sandboxes } = (err ?? {}) as Partial<ApiError>
  return code === "running_limit" ? (sandboxes ?? []) : null
}
