import { EyeIcon, KeyboardIcon } from "lucide-react"

import { untilText } from "@/lib/sharing"
import { cn } from "@/lib/utils"
import { useSharedSessions } from "./use-sharing"

/** Sessões de outras pessoas, na barra lateral. Some quando não há nenhuma. */
export function SharedWithMe({
  now,
  selected,
  onSelect,
}: {
  now: Date
  selected: string | null
  onSelect: (shareId: string) => void
}) {
  const { data = [] } = useSharedSessions()
  if (data.length === 0) {
    return null
  }
  return (
    <section aria-labelledby="shared-with-me" className="flex max-h-48 shrink-0 flex-col border-t border-border py-2">
      <h2 id="shared-with-me" className="px-4 pb-1 text-xs font-medium text-muted-foreground">
        Compartilhadas comigo
      </h2>
      <ul className="min-h-0 overflow-y-auto px-2">
        {data.map((s) => (
          <li key={s.id}>
            <button
              type="button"
              aria-current={selected === s.id ? "true" : undefined}
              className={cn(
                "flex min-h-11 w-full items-center gap-2 rounded-md px-2 py-1 text-left outline-hidden transition-colors hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-sidebar-ring",
                selected === s.id && "bg-sidebar-accent font-medium"
              )}
              onClick={() => onSelect(s.id)}
            >
              {s.controlUntil ? (
                <KeyboardIcon aria-hidden className="size-4 shrink-0 text-primary" />
              ) : (
                <EyeIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
              )}
              <span className="min-w-0">
                <span className="block truncate text-sm" title={`${s.sandboxTitle}, sessão ${s.session}`}>
                  {s.sandboxTitle}
                </span>
                <span className="block truncate text-xs font-normal text-muted-foreground">
                  {s.controlUntil
                    ? `Digite até ${untilText(s.controlUntil, now)}, ${s.ownerName}`
                    : `${s.ownerName}, até ${untilText(s.expiresAt, now)}`}
                </span>
              </span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}
