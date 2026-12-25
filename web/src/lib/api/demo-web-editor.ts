import { ApiError, type PlatformApi, type Policy, type WebEditor } from "./types"

type WebEditorApi = Pick<PlatformApi, "getWebEditor" | "openWebEditor" | "endWebEditor">

interface Deps {
  now: () => number
  rules: (sandboxId: string) => Pick<Policy["sandbox"], "webEditor" | "webEditorSeconds" | "webEditorMemoryMb">
}

/** Quanto a demonstração espera para fingir que o editor iniciou. */
const READY_AFTER_MS = 4_000

/** O editor no navegador da demonstração: passa pelos mesmos estados, mas não há o que abrir. */
export function demoWebEditor({ now, rules }: Deps): { api: WebEditorApi; open: () => number } {
  const editors = new Map<string, { at: number; editor: WebEditor }>()
  let counter = 0
  const end = (id: string, reason: string) => {
    const open = editors.get(id)
    if (open && open.editor.status !== "ended") open.editor = { id: open.editor.id, status: "ended", reason }
  }
  const of = (id: string) => {
    const { webEditor, webEditorSeconds } = rules(id)
    const open = editors.get(id)
    if (!open) return undefined
    if (!webEditor.value) end(id, `${webEditor.origin === "team" ? "o time" : "a organização"} não deixa abri-lo`)
    if (now() >= open.at + webEditorSeconds.value * 1000) end(id, "o prazo dele acabou")
    if (open.editor.status === "starting" && now() - open.at >= READY_AFTER_MS) {
      const expiresAt = new Date(open.at + webEditorSeconds.value * 1000).toISOString()
      open.editor = { ...open.editor, status: "ready", url: "about:blank", expiresAt }
    }
    return open.editor
  }
  return {
    open: () => [...editors.keys()].filter((id) => of(id)?.status !== "ended").length,
    api: {
      async getWebEditor(id) {
        const { webEditor, webEditorSeconds, webEditorMemoryMb } = rules(id)
        return {
          allowed: webEditor,
          seconds: webEditorSeconds,
          memoryMb: webEditorMemoryMb,
          idleSeconds: 900,
          editor: of(id),
        }
      },
      async openWebEditor(id) {
        if (!rules(id).webEditor.value) {
          throw new ApiError(403, "web_editor_not_allowed", "A organização não deixa abrir o editor no navegador.")
        }
        const current = of(id)
        if (current && current.status !== "ended") return current
        const editor: WebEditor = { id: `wed-${++counter}`, status: "starting" }
        editors.set(id, { at: now(), editor })
        return editor
      },
      async endWebEditor(id) {
        end(id, "você o encerrou")
      },
    },
  }
}
