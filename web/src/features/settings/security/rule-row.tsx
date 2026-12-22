import type { ReactNode } from "react"

import type { PolicyOrigin } from "@/lib/api"

const ORIGIN: Record<PolicyOrigin, string> = {
  installation: "Padrão da plataforma",
  organization: "Definido pela organização",
  team: "Definido pelo time",
}

/** Uma regra: o que ela faz, o valor ou o campo que a muda, e de quem é o valor. */
export function RuleRow({
  label,
  htmlFor,
  help,
  origin,
  note,
  children,
}: {
  label: string
  /** O campo da regra, quando a pessoa pode mudá-la. */
  htmlFor?: string
  help: ReactNode
  origin?: PolicyOrigin
  note?: string
  children: ReactNode
}) {
  return (
    <li className="flex flex-col gap-2 py-3 md:flex-row md:justify-between md:gap-8">
      <div className="flex max-w-[60ch] min-w-0 flex-col gap-1">
        {htmlFor ? (
          <label htmlFor={htmlFor} className="text-sm font-medium">
            {label}
          </label>
        ) : (
          <p className="text-sm font-medium">{label}</p>
        )}
        <p className="text-sm text-muted-foreground">{help}</p>
      </div>
      <div className="flex w-full flex-col gap-1 md:w-64 md:shrink-0">
        {children}
        {origin && <p className="text-xs text-muted-foreground">{ORIGIN[origin]}</p>}
        {note && <p className="text-xs text-muted-foreground">{note}</p>}
      </div>
    </li>
  )
}

/** As regras de um assunto. */
export function RuleList({ children }: { children: ReactNode }) {
  return <ul className="flex flex-col divide-y divide-border border-y border-border">{children}</ul>
}
