import { useEffect, type ReactNode } from "react"

import { focusField, onEscape } from "./use-duplicate"

/** Em volta do formulário de criar, quando ele abre preenchido por uma cópia. */
export function DuplicateForm({
  from,
  note,
  focus,
  onCancel,
  children,
}: {
  /** O nome do original. */
  from: string
  /** O que não veio junto e como a cópia nasce. */
  note?: ReactNode
  /** O id do campo do nome. */
  focus: string
  onCancel: () => void
  children: ReactNode
}) {
  useEffect(() => focusField(focus), [focus])
  return (
    <div className="flex flex-col gap-4" onKeyDown={onEscape(onCancel)}>
      {note && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Cópia de <span className="font-medium break-words text-foreground">{from}</span>. {note}
        </p>
      )}
      {children}
    </div>
  )
}
