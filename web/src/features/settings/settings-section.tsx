import type { ReactNode } from "react"

/** Um assunto das configurações: título, explicação curta e conteúdo. */
export function SettingsSection({ title, description, children }: { title: string; description: ReactNode; children: ReactNode }) {
  return (
    <section className="flex max-w-4xl flex-col gap-6 px-6 py-5 lg:px-8">
      <div className="flex max-w-[65ch] flex-col gap-1">
        <h2 className="text-base font-semibold">{title}</h2>
        <p className="text-sm text-muted-foreground">{description}</p>
      </div>
      {children}
    </section>
  )
}

/** Parte de um assunto, com título próprio e, se houver, a ação dela. */
export function SettingsGroupBlock({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-3">
      <div className="flex min-h-8 items-center justify-between gap-3">
        <h3 className="text-sm font-medium">{title}</h3>
        {action}
      </div>
      {children}
    </div>
  )
}
