import { useQuery } from "@tanstack/react-query"
import { CircleCheckIcon, CircleDashedIcon, CircleAlertIcon, RefreshCwIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type Connection, type TokenPermission, type TokenPermissionKey } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import type { ScmProvider } from "@/lib/scm"
import { cn } from "@/lib/utils"
import { LoadError } from "../load-error"

/** O que cada permissão deixa o agente fazer, nas palavras de cada servidor. */
const ACTIONS: Record<ScmProvider, Partial<Record<TokenPermissionKey, string>>> = {
  gitlab: {
    contents: "Clonar e enviar branches",
    merge_requests: "Abrir merge requests",
    issues: "Comentar, fechar e pôr labels nas issues",
    boards: "Mover cartões nos quadros",
  },
  github: {
    contents: "Clonar e enviar branches",
    merge_requests: "Abrir pull requests",
    issues: "Comentar, fechar e pôr labels nas issues",
    boards: "Mover cartões no GitHub Projects",
    workflows: "Mudar arquivos em .github/workflows",
    actions: "Ler o CI, para corrigir as falhas",
  },
}

const STATE = {
  granted: { icon: CircleCheckIcon, label: "Permitido", tone: "text-success" },
  missing: { icon: CircleAlertIcon, label: "Falta", tone: "text-warning" },
  unknown: { icon: CircleDashedIcon, label: "Não conferido", tone: "text-muted-foreground" },
} satisfies Record<TokenPermission["state"], unknown>

/** Confere ao vivo o que o token da conta permite e diz o que falta. */
export function TokenPermissions({ connection: { id, teamId, provider, auth } }: { connection: Connection }) {
  const report = useQuery({
    queryKey: queryKeys.connectionPermissions(id),
    queryFn: () => api.getConnectionPermissions(id, teamId),
    staleTime: 5 * 60_000,
  })
  const missing = report.data?.permissions.filter((p) => p.state === "missing").length ?? 0
  return (
    <section aria-labelledby={`${id}-token`} className="flex max-w-2xl flex-col gap-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <h3 id={`${id}-token`} className="text-sm font-medium">
          {auth === "oauth"
            ? "O que a autorização permite"
            : auth === "installation"
              ? "O que a instalação permite"
              : "O que o token permite"}
        </h3>
        {report.data && (
          <span className="text-sm text-muted-foreground">
            {auth === "oauth" || auth === "installation" ? "" : "Token "}
            {report.data.kind}
            {missing > 0 && `, ${missing === 1 ? "1 permissão falta" : `${missing} permissões faltam`}`}
          </span>
        )}
        <Button
          variant="ghost"
          size="sm"
          className="ms-auto pointer-coarse:h-11"
          onClick={() => void report.refetch()}
          disabled={report.isFetching}
        >
          <RefreshCwIcon data-icon="inline-start" className={cn(report.isFetching && "motion-safe:animate-spin")} />
          Conferir de novo
        </Button>
      </div>
      {report.isPending && <Skeleton className="h-40 w-full" />}
      {report.isError && <LoadError what="as permissões" error={report.error} onRetry={() => void report.refetch()} />}
      {report.data && (
        <ul className="flex flex-col divide-y divide-border border-y border-border">
          {report.data.permissions.map((p) => (
            <PermissionRow key={p.key} action={ACTIONS[provider][p.key] ?? p.key} permission={p} />
          ))}
        </ul>
      )}
      {!!report.data?.unchecked && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          {report.data.unchecked === 1
            ? "1 repositório das automações não foi conferido"
            : `${report.data.unchecked} repositórios das automações não foram conferidos`}
          : são muitos para conferir de uma vez.
        </p>
      )}
    </section>
  )
}

function PermissionRow({ action, permission }: { action: string; permission: TokenPermission }) {
  const { icon: Icon, label, tone } = STATE[permission.state]
  return (
    <li className="flex gap-3 py-2.5">
      <Icon aria-hidden className={cn("mt-0.5 size-4 shrink-0", tone)} />
      <div className="flex min-w-0 flex-col gap-0.5">
        <p className="text-sm">
          {action}
          <span className="sr-only">: {label}</span>
        </p>
        <p className="max-w-[65ch] text-sm text-muted-foreground">{permission.detail}</p>
      </div>
    </li>
  )
}
