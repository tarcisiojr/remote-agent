import type { SandboxLoss, SandboxState } from "./api"

/** Rótulos em português para os estados de sandbox. */
export const SANDBOX_STATE_LABEL: Record<SandboxState, string> = {
  provisioning: "criando",
  running: "rodando",
  suspending: "suspendendo",
  suspended: "suspensa",
  resuming: "retomando",
  deleting: "apagando",
  failed: "falhou",
}

/** Estados em que uma operação está em andamento. */
export function isBusy(state: SandboxState): boolean {
  return state === "provisioning" || state === "suspending" || state === "resuming" || state === "deleting"
}

/** Ações disponíveis em cada estado (espelha a máquina de estados do control plane). */
export function availableActions(state: SandboxState): Array<"suspend" | "resume" | "delete"> {
  switch (state) {
    case "running":
      return ["suspend", "delete"]
    case "suspended":
      return ["resume", "delete"]
    case "failed":
      return ["resume", "delete"]
    default:
      return []
  }
}

/** Texto de status de uma sandbox na lista, considerando a conexão do agentd. */
export function sandboxStatusText(state: SandboxState, connected: boolean, loss?: SandboxLoss): string | null {
  if (loss) {
    return loss === "workspace" ? "perdida" : "sem ambiente"
  }
  if (state === "running") {
    return connected ? null : "conectando"
  }
  return SANDBOX_STATE_LABEL[state]
}
