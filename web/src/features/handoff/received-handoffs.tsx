import { ArrowRightLeftIcon } from "lucide-react"

import { untilText } from "@/lib/sharing"
import { useReceivedHandoffs } from "./use-handoffs"

/** Trabalhos que esperam a resposta da pessoa, na barra lateral. Some quando não há nenhum. */
export function ReceivedHandoffs({ now, onSelect }: { now: Date; onSelect: (id: string) => void }) {
  const { data = [] } = useReceivedHandoffs()
  if (data.length === 0) {
    return null
  }
  return (
    <section
      aria-labelledby="received-handoffs"
      className="flex max-h-48 shrink-0 flex-col border-t border-border py-2"
    >
      <h2 id="received-handoffs" className="px-4 pb-1 text-xs font-medium text-muted-foreground">
        Passadas para você
      </h2>
      <ul className="min-h-0 overflow-y-auto px-2">
        {data.map((h) => (
          <li key={h.id}>
            <button
              type="button"
              aria-haspopup="dialog"
              className="flex min-h-11 w-full items-center gap-2 rounded-md px-2 py-1 text-left outline-hidden transition-colors hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-sidebar-ring"
              onClick={() => onSelect(h.id)}
            >
              <ArrowRightLeftIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0">
                <span className="block truncate text-sm" title={h.title}>
                  {h.title}
                </span>
                <span className="block truncate text-xs text-muted-foreground">
                  {h.ownerName}, até {untilText(h.expiresAt, now)}
                </span>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}
