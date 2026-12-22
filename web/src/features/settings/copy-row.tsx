import { CopyIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"

/** Copia um texto e avisa o que foi copiado. */
export async function copyText(text: string, what: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success("Copiado", { description: what })
  } catch {
    toast.error("Não foi possível copiar", { description: "Selecione o texto e copie manualmente." })
  }
}

/** Valor para levar a outro lugar, com botão de copiar. */
export function CopyRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex min-w-0 items-center gap-2">
      <span className="w-24 shrink-0 text-xs text-muted-foreground">{label}</span>
      <code className="min-w-0 flex-1 truncate rounded-md bg-muted px-2 py-1 font-mono text-xs">{value}</code>
      <Button
        variant="ghost"
        size="icon-sm"
        className="pointer-coarse:size-11"
        aria-label={`Copiar ${label}`}
        onClick={() => void copyText(value, label)}
      >
        <CopyIcon />
      </Button>
    </div>
  )
}
