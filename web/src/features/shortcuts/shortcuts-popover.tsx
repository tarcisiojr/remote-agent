import { KeyboardIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Kbd, KbdGroup } from "@/components/ui/kbd"
import {
  Popover,
  PopoverContent,
  PopoverDescription,
  PopoverHeader,
  PopoverTitle,
  PopoverTrigger,
} from "@/components/ui/popover"
import { usePanel, type PanelProps } from "@/features/header/use-panel"
import { SHORTCUT_HINTS, type ShortcutAction } from "@/lib/shortcuts"

const LABELS: Record<ShortcutAction, string> = {
  "go-to": "Ir para sessão ou sandbox",
  "next-session": "Próxima sessão",
  "previous-session": "Sessão anterior",
  "next-alert": "Próxima que espera você",
  overview: "Visão geral",
  focus: "Voltar ao terminal",
  attach: "Anexar arquivo",
}

/** Lista de atalhos, aberta por um botão no cabeçalho. */
export function ShortcutsPopover({ ref, menu }: PanelProps) {
  const [open, setOpen] = usePanel(ref)
  return (
    <Popover open={open} onOpenChange={setOpen}>
      {!menu && (
        <PopoverTrigger
          render={
            <Button
              variant="ghost"
              size="sm"
              title="Atalhos de teclado"
              className="text-muted-foreground pointer-coarse:h-11 pointer-coarse:min-w-11"
            >
              <KeyboardIcon data-icon="inline-start" />
              <span className="hidden @min-[60rem]/header:inline">Atalhos</span>
              <span className="sr-only @min-[60rem]/header:hidden">Atalhos de teclado</span>
            </Button>
          }
        />
      )}
      <PopoverContent anchor={menu} finalFocus={menu} align="end" className="w-72">
        <PopoverHeader>
          <PopoverTitle>Atalhos de teclado</PopoverTitle>
          <PopoverDescription>Funcionam inclusive com o foco no terminal.</PopoverDescription>
        </PopoverHeader>
        <dl className="flex flex-col gap-2 text-sm">
          {(Object.keys(LABELS) as ShortcutAction[]).map((action) => (
            <div key={action} className="flex items-center justify-between gap-4">
              <dt>{LABELS[action]}</dt>
              <dd>
                <KbdGroup>
                  {SHORTCUT_HINTS[action].map((k) => (
                    <Kbd key={k}>{k}</Kbd>
                  ))}
                </KbdGroup>
              </dd>
            </div>
          ))}
          <div className="flex items-center justify-between gap-4 text-muted-foreground">
            <dt>Colar print no terminal</dt>
            <dd>
              <KbdGroup>
                <Kbd>Ctrl</Kbd>
                <Kbd>V</Kbd>
              </KbdGroup>
            </dd>
          </div>
        </dl>
      </PopoverContent>
    </Popover>
  )
}
