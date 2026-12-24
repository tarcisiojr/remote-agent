import type { SessionView } from "@/features/sessions/model"

/** Sessão de exemplo para os testes, com o que cada um precisa mudar. */
export function makeSession(p: Partial<SessionView> = {}): SessionView {
  return {
    key: "sbx-1/fix",
    sandboxId: "sbx-1",
    sandboxLabel: "Login",
    name: "fix",
    label: "fix",
    background: false,
    lastActivity: new Date("2026-12-20T11:59:00Z"),
    status: "active",
    preview: [],
    attached: 0,
    unseen: false,
    recording: false,
    ...p,
  }
}
