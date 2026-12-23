import { useState, type ReactNode, type RefObject } from "react"
import {
  ArrowDownIcon,
  ArrowLeftIcon,
  ArrowRightIcon,
  ArrowUpIcon,
  ClipboardPasteIcon,
  CornerDownLeftIcon,
  ExternalLinkIcon,
  PaperclipIcon,
  SendHorizontalIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Popover, PopoverContent, PopoverHeader, PopoverTitle, PopoverTrigger } from "@/components/ui/popover"
import { Textarea } from "@/components/ui/textarea"
import type { TerminalHandle } from "./terminal-view"

interface Key {
  label: string
  content: ReactNode
  data: string
}

const MAIN_KEYS: Key[] = [
  { label: "Esc", content: "Esc", data: "\x1b" },
  { label: "Enter", content: <CornerDownLeftIcon />, data: "\r" },
  { label: "Seta para cima", content: <ArrowUpIcon />, data: "\x1b[A" },
  { label: "Seta para baixo", content: <ArrowDownIcon />, data: "\x1b[B" },
]
const MORE_KEYS: Key[] = [
  { label: "Seta para a esquerda", content: <ArrowLeftIcon />, data: "\x1b[D" },
  { label: "Seta para a direita", content: <ArrowRightIcon />, data: "\x1b[C" },
  { label: "Tab", content: "Tab", data: "\t" },
  { label: "Shift + Tab", content: "⇧ Tab", data: "\x1b[Z" },
  { label: "Control + C", content: "Ctrl C", data: "\x03" },
]

/**
 * Controles para quem não tem teclado físico: um campo para escrever ao agente
 * (a sugestão de palavras do celular não funciona direito no terminal) e as
 * teclas que o teclado virtual não tem.
 */
export function TouchControls({
  terminal,
  onAttach,
}: {
  terminal: RefObject<TerminalHandle | null>
  /** Ausente, não dá para anexar. */
  onAttach?: () => void
}) {
  const [text, setText] = useState("")
  const send = () => {
    // Recusado pelo terminal, o texto fica no campo para tentar de novo.
    if (text.trim() && terminal.current?.submit(text)) {
      setText("")
    }
  }
  const paste = async () => {
    try {
      const copied = await navigator.clipboard.readText()
      if (copied) {
        terminal.current?.paste(copied)
      }
    } catch {
      toast.error("O navegador não deixou ler a área de transferência", {
        description: "Cole no campo de texto e toque em Enviar.",
      })
    }
  }

  return (
    <div className="flex flex-col gap-1.5 border-t border-border bg-background py-2">
      <form
        className="flex items-end gap-2 px-2"
        onSubmit={(e) => {
          e.preventDefault()
          send()
        }}
      >
        <Textarea
          value={text}
          onChange={(e) => setText(e.target.value)}
          rows={1}
          aria-label="Mensagem para o agente"
          placeholder="Escreva para o agente"
          className="max-h-32 min-h-11 flex-1 resize-none"
        />
        <Button type="submit" size="icon" className="size-11" aria-label="Enviar" disabled={!text.trim()}>
          <SendHorizontalIcon />
        </Button>
      </form>
      <div
        role="toolbar"
        aria-label="Teclas do terminal"
        className="flex [scrollbar-width:none] gap-1 overflow-x-auto px-2"
      >
        <TouchKeys keys={MAIN_KEYS} terminal={terminal} />
        <TouchKey label="Colar" onPress={() => void paste()}>
          <ClipboardPasteIcon data-icon="inline-start" />
          Colar
        </TouchKey>
        <LinksPopover terminal={terminal} />
        <TouchKeys keys={MORE_KEYS} terminal={terminal} />
        {onAttach && (
          <TouchKey label="Anexar arquivo" onPress={onAttach}>
            <PaperclipIcon data-icon="inline-start" />
            Anexar
          </TouchKey>
        )}
      </div>
    </div>
  )
}

function TouchKeys({ keys, terminal }: { keys: Key[]; terminal: RefObject<TerminalHandle | null> }) {
  return keys.map((key) => (
    <TouchKey key={key.label} label={key.label} onPress={() => terminal.current?.key(key.data)}>
      {key.content}
    </TouchKey>
  ))
}

function TouchKey({ label, onPress, children }: { label: string; onPress: () => void; children: ReactNode }) {
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      aria-label={label}
      className="h-11 min-w-11 shrink-0"
      // Sem tirar o foco de onde está, o teclado virtual não abre nem fecha.
      onPointerDown={(e) => e.preventDefault()}
      onClick={onPress}
    >
      {children}
    </Button>
  )
}

/** Endereços que aparecem no terminal, como o do login: lá não dá para tocar neles. */
function LinksPopover({ terminal }: { terminal: RefObject<TerminalHandle | null> }) {
  const [links, setLinks] = useState<string[]>([])
  return (
    <Popover onOpenChange={(open) => open && setLinks(terminal.current?.links() ?? [])}>
      <PopoverTrigger
        render={
          <Button type="button" variant="outline" size="sm" className="h-11 shrink-0">
            <ExternalLinkIcon data-icon="inline-start" />
            Links
          </Button>
        }
      />
      <PopoverContent side="top" align="end" className="w-80 max-w-[calc(100vw-1rem)]">
        <PopoverHeader>
          <PopoverTitle>Links no terminal</PopoverTitle>
        </PopoverHeader>
        {links.length === 0 ? (
          <p className="text-muted-foreground">Nenhum link na tela agora.</p>
        ) : (
          <ul className="flex max-h-60 flex-col overflow-y-auto">
            {links.map((link) => (
              <li key={link}>
                <a
                  href={link}
                  target="_blank"
                  rel="noreferrer noopener"
                  className="line-clamp-2 min-h-11 py-2 font-mono text-xs break-all underline underline-offset-2"
                >
                  {link}
                </a>
              </li>
            ))}
          </ul>
        )}
      </PopoverContent>
    </Popover>
  )
}
