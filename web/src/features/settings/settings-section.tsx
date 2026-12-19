import type { ReactNode } from "react"

/** Bloco de configurações: título, explicação curta e conteúdo, sem cartões. */
export function SettingsSection({
  title,
  description,
  children,
}: {
  title: string
  description: string
  children: ReactNode
}) {
  return (
    <section className="flex flex-col gap-4 border-b border-border px-6 py-6 last:border-b-0">
      <div className="flex max-w-2xl flex-col gap-1">
        <h2 className="text-sm font-semibold">{title}</h2>
        <p className="text-sm text-muted-foreground">{description}</p>
      </div>
      {children}
    </section>
  )
}
