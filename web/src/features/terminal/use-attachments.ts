import { useCallback, type RefObject } from "react"
import { toast } from "sonner"

import { api } from "@/lib/api"
import { attachmentName } from "@/lib/attachments"
import { quoteForShell } from "@/lib/terminal-protocol"
import type { TerminalHandle } from "./terminal-view"

/**
 * Envia anexos para a sandbox e digita o caminho de cada um no terminal,
 * como o Claude Code recebe imagens e arquivos quando roda localmente.
 */
export function useAttachments(
  sandboxId: string,
  session: string,
  terminal: RefObject<Pick<TerminalHandle, "type"> | null>
) {
  return useCallback(
    async (files: File[]) => {
      for (const original of files) {
        const name = attachmentName(original, new Date())
        const file = name === original.name ? original : new File([original], name, { type: original.type })
        const id = toast.loading(`Enviando ${name}…`)
        try {
          const { path } = await api.uploadAttachment(sandboxId, file, session)
          terminal.current?.type(`${quoteForShell(path)} `)
          toast.success(`${name} anexado`, { id, description: path })
        } catch (err) {
          const message = err instanceof Error ? err.message : "Erro desconhecido."
          toast.error(`Não foi possível anexar ${name}`, { id, description: message })
        }
      }
    },
    [sandboxId, session, terminal]
  )
}
