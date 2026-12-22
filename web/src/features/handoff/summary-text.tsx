import { cn } from "@/lib/utils"

/** O resumo escrito por outra pessoa, como texto puro: sem links nem formatação. */
export function SummaryText({ text, label, className }: { text: string; label: string; className?: string }) {
  return (
    <div
      role="region"
      aria-label={label}
      // Rola por teclado também.
      tabIndex={0}
      className={cn(
        "max-h-56 overflow-y-auto rounded-md bg-muted px-3 py-2 text-sm wrap-anywhere whitespace-pre-wrap outline-hidden focus-visible:ring-3 focus-visible:ring-ring/50",
        className
      )}
    >
      {text}
    </div>
  )
}
