import { useState } from "react"

import { Button } from "@/components/ui/button"
import type { Playbook } from "@/lib/api"
import { diffLines, playbookText } from "@/lib/playbooks"
import { cn } from "@/lib/utils"

const SAID = { "+": "Entra: ", "-": "Sai: ", " ": "" }

/** O que muda entre a versão em uso e a nova. O sinal e a leitura dizem o que a cor diz. */
export function PlaybookDiff({ before, after }: { before: Playbook; after: Playbook }) {
  const lines = diffLines(playbookText(before), playbookText(after))
  if (lines.every((l) => l.mark === " ")) {
    return <p className="text-sm text-muted-foreground">O texto e os campos são iguais aos da versão em uso.</p>
  }
  return (
    <div
      role="region"
      tabIndex={0}
      aria-label="O que muda na versão nova"
      className="max-h-72 w-full overflow-auto rounded-md bg-muted/50 py-2 font-mono text-xs leading-5 outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
    >
      {lines.map((l, i) => (
        <div
          key={i}
          className={cn("flex gap-2 px-3", l.mark === "+" && "bg-success/10", l.mark === "-" && "bg-destructive/10")}
        >
          <span aria-hidden className="shrink-0 select-none">
            {l.mark === " " ? "\u00a0" : l.mark}
          </span>
          <span className="min-w-0 break-words whitespace-pre-wrap">
            {SAID[l.mark] && <span className="sr-only">{SAID[l.mark]}</span>}
            {l.text}
          </span>
        </div>
      ))}
    </div>
  )
}

/** Aviso de versão nova, com a diferença antes do aceite. */
export function NewVersion({
  before,
  after,
  version,
  canAccept,
  onAccept,
}: {
  before: Playbook
  after: Playbook
  version: number
  canAccept: boolean
  onAccept: () => void
}) {
  const [open, setOpen] = useState(false)
  return (
    <div className="flex flex-col items-start gap-2">
      <p className="text-sm">
        O playbook tem a versão {version}. Nada muda aqui até {canAccept ? "você" : "o dono"} aceitar.
      </p>
      <div className="flex flex-wrap gap-1">
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="pointer-coarse:h-11"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
        >
          {open ? "Esconder o que muda" : "Ver o que muda"}
        </Button>
        {open && canAccept && (
          <Button type="button" variant="outline" size="sm" className="pointer-coarse:h-11" onClick={onAccept}>
            Usar a versão {version}
          </Button>
        )}
      </div>
      {open && <PlaybookDiff before={before} after={after} />}
    </div>
  )
}
