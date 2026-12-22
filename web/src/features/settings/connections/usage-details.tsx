import type { ReactNode } from "react"

import { Button } from "@/components/ui/button"
import { sandboxLabel } from "@/features/sessions/model"
import type { ConnectionUsage } from "@/lib/api"

/** Aonde levam os nomes do que usa uma conta. */
export interface UsageLinks {
  onShowSandbox: (sandboxId: string) => void
  onOpenAutomation: () => void
}

/** O que usa uma conta e deixaria de falar com o repositório. */
export function UsageDetails({
  usage,
  title,
  empty,
  onShowSandbox,
  onOpenAutomation,
}: { usage: ConnectionUsage; title: string; empty: string } & UsageLinks) {
  const { sandboxes, triggers } = usage
  if (sandboxes.length + triggers.length === 0) {
    return <p className="text-sm text-muted-foreground">{empty}</p>
  }
  return (
    <div className="flex min-w-0 flex-col gap-3 text-sm">
      <p>{title}</p>
      <div className="flex max-h-56 flex-col gap-3 overflow-y-auto">
        {sandboxes.length > 0 && (
          <UsageList title="Sandboxes">
            {sandboxes.map((s) => (
              <UsageItem key={s.id} repoUrl={s.repoUrl} owner={s.owner} onClick={() => onShowSandbox(s.id)}>
                {sandboxLabel(s)}
              </UsageItem>
            ))}
          </UsageList>
        )}
        {triggers.length > 0 && (
          <UsageList title="Gatilhos e tarefas agendadas">
            {triggers.map((t) => (
              <UsageItem key={t.id} repoUrl={t.repoUrl} owner={t.owner} onClick={onOpenAutomation}>
                {t.name || "Gatilho do repositório"}
              </UsageItem>
            ))}
          </UsageList>
        )}
      </div>
    </div>
  )
}

function UsageList({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-1">
      <h3 className="text-xs font-medium text-muted-foreground">{title}</h3>
      <ul className="flex flex-col">{children}</ul>
    </section>
  )
}

function UsageItem({
  repoUrl,
  owner,
  onClick,
  children,
}: {
  repoUrl: string
  owner?: string
  onClick: () => void
  children: ReactNode
}) {
  return (
    <li className="flex min-w-0 flex-wrap items-baseline gap-x-2">
      <Button variant="link" size="sm" className="h-7 max-w-full px-0 pointer-coarse:h-11" onClick={onClick}>
        <span className="truncate">{children}</span>
      </Button>
      {owner && <span className="text-xs text-muted-foreground">de {owner}</span>}
      <span className="min-w-0 truncate font-mono text-xs text-muted-foreground">
        {repoUrl.replace(/^https:\/\//, "")}
      </span>
    </li>
  )
}
