import { useId } from "react"
import { CopyIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { FieldDescription, FieldLabel } from "@/components/ui/field"
import { copyText } from "@/features/settings/copy-row"

/** Começar com o pedido escolhido ao criar a sandbox. Ele só serve uma vez. */
export function SavedPromptField({
  text,
  accepts,
  checked,
  onChange,
}: {
  text: string
  /** O agente escolhido recebe uma mensagem ao abrir. */
  accepts: boolean
  checked: boolean
  onChange: (checked: boolean) => void
}) {
  const id = useId()
  return (
    <div className="flex min-w-0 flex-col gap-2">
      {accepts ? (
        <div className="flex items-center gap-2 pointer-coarse:min-h-11">
          <Checkbox id={id} checked={checked} onCheckedChange={onChange} />
          <FieldLabel htmlFor={id}>Começar com o pedido escolhido ao criar</FieldLabel>
        </div>
      ) : (
        <FieldDescription>
          Este agente não recebe uma mensagem ao abrir. Copie o pedido escolhido ao criar e cole no terminal.
        </FieldDescription>
      )}
      <pre
        tabIndex={0}
        aria-label="Pedido escolhido ao criar"
        className="max-h-40 w-full overflow-auto rounded-md bg-muted/50 px-3 py-2 font-mono text-xs leading-5 break-words whitespace-pre-wrap outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
      >
        {text}
      </pre>
      {!accepts && (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="self-start pointer-coarse:h-11"
          onClick={() => void copyText(text, "pedido")}
        >
          <CopyIcon data-icon="inline-start" />
          Copiar
        </Button>
      )}
    </div>
  )
}
