import { CodeXmlIcon } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { usePanel, type PanelProps } from "@/features/header/use-panel"
import type { SandboxView } from "@/features/sessions/model"
import { EditorDialog } from "./editor-dialog"

/**
 * Mostra as formas de abrir a sandbox num editor, e quantos estão em uso. Sem nenhuma, só o
 * botão some: com a janela aberta, a pessoa ainda lê por que o editor foi encerrado.
 */
export function EditorButton({
  ref,
  menu,
  sandbox,
  usable,
  connected,
}: PanelProps & { sandbox: SandboxView; usable: boolean; connected: number }) {
  const [open, setOpen] = usePanel(ref)
  const state = connected === 1 ? "1 editor em uso" : `${connected} editores em uso`
  const label = connected > 0 ? `Abrir no editor: ${state}` : "Abrir no editor"
  return (
    <>
      {!menu && usable && (
        <Button
          variant="ghost"
          size="sm"
          title={label}
          aria-label={label}
          className="relative pointer-coarse:h-11 pointer-coarse:min-w-11"
          onClick={() => setOpen(true)}
        >
          <CodeXmlIcon data-icon="inline-start" />
          {connected > 0 && (
            <Badge
              aria-hidden
              className="absolute bottom-1/2 left-1/2 mb-0.5 ml-0.5 h-4 min-w-4 px-1 text-[0.6875rem] tabular-nums @min-[84rem]/header:static @min-[84rem]/header:m-0"
            >
              {connected}
            </Badge>
          )}
          <span aria-hidden className="hidden @min-[84rem]/header:inline">
            Editor
          </span>
        </Button>
      )}
      <EditorDialog sandbox={sandbox} open={open} onOpenChange={setOpen} finalFocus={menu} />
    </>
  )
}
