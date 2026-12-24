import { ApiError, type EditorAccess, type PlatformApi, type Policy } from "./types"

type EditorApi = Pick<PlatformApi, "getSandboxEditors" | "createEditorCode" | "endEditor" | "listEditorDownloads">

interface Deps {
  now: () => number
  rules: (sandboxId: string) => Pick<Policy["sandbox"], "editor" | "editorSeconds">
}

const LIMIT = 4
/** Quanto a demonstração espera para fingir que o código foi usado. */
const USED_AFTER_MS = 12_000

/** O editor da demonstração: não há sandbox, e o código se "usa" sozinho depois de um tempo. */
export function demoEditor({ now, rules }: Deps): EditorApi {
  const accesses = new Map<string, EditorAccess[]>()
  let code: { sandboxId: string; at: number } | null = null
  let counter = 0
  const of = (id: string) => (accesses.get(id) ?? []).filter((a) => Date.parse(a.expiresAt) > now())
  return {
    async getSandboxEditors(id) {
      const { editor, editorSeconds } = rules(id)
      if (code?.sandboxId === id && now() - code.at >= USED_AFTER_MS) {
        code = null
        accesses.set(id, [
          ...of(id),
          {
            id: `edt-${++counter}`,
            device: "darwin/arm64",
            startedAt: new Date(now()).toISOString(),
            expiresAt: new Date(now() + editorSeconds.value * 1000).toISOString(),
            connections: 1,
            lastUsedAt: new Date(now()).toISOString(),
          },
        ])
      }
      return { allowed: editor, seconds: editorSeconds, limit: LIMIT, accesses: editor.value ? of(id) : [] }
    },
    async createEditorCode(id) {
      if (!rules(id).editor.value) {
        throw new ApiError(403, "editor_not_allowed", "A organização não deixa abrir as sandboxes no editor.")
      }
      code = { sandboxId: id, at: now() }
      return { code: "rac_demonstracao4k7m2x", expiresAt: new Date(now() + 300_000).toISOString() }
    },
    async endEditor(id, accessId) {
      accesses.set(
        id,
        of(id).filter((a) => a.id !== accessId)
      )
    },
    async listEditorDownloads() {
      return ["darwin-arm64", "darwin-amd64", "linux-amd64", "linux-arm64"].map((system, i) => ({
        name: `ra-editor-${system}`,
        sha256: `${i}f3a`.repeat(16),
      }))
    },
  }
}
