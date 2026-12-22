import { useId, useState } from "react"
import { CopyIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { FieldDescription, FieldLabel } from "@/components/ui/field"
import { copyText } from "@/features/settings/copy-row"
import type { SandboxBrief } from "@/lib/api"
import { SummaryText } from "./summary-text"

/** Começar a sessão com o resumo de quem passou o trabalho, e ler o que ele diz. */
export function BriefField({
  brief,
  accepts,
  checked,
  onChange,
}: {
  brief: SandboxBrief
  /** O agente escolhido recebe uma mensagem ao abrir. */
  accepts: boolean
  checked: boolean
  onChange: (checked: boolean) => void
}) {
  const id = useId()
  const [open, setOpen] = useState(false)
  return (
    <div className="flex min-w-0 flex-col gap-2">
      {accepts ? (
        <div className="flex items-center gap-2 pointer-coarse:min-h-11">
          <Checkbox id={id} checked={checked} onCheckedChange={onChange} />
          <FieldLabel htmlFor={id}>Começar com o resumo de {brief.fromName}</FieldLabel>
        </div>
      ) : (
        <FieldDescription>
          Este agente não recebe uma mensagem ao abrir. Copie o resumo de {brief.fromName} e cole no terminal.
        </FieldDescription>
      )}
      <div className="flex gap-1">
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="pointer-coarse:h-11"
          aria-expanded={open}
          aria-controls={`${id}-text`}
          onClick={() => setOpen(!open)}
        >
          {open ? "Esconder resumo" : "Ver resumo"}
        </Button>
        {(open || !accepts) && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => void copyText(brief.text, "resumo")}
          >
            <CopyIcon data-icon="inline-start" />
            Copiar
          </Button>
        )}
      </div>
      <div id={`${id}-text`} hidden={!open}>
        <SummaryText text={brief.text} label={`Resumo de ${brief.fromName}`} />
      </div>
    </div>
  )
}
