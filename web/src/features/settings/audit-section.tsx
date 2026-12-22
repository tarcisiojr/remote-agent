import { useState } from "react"

import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { api, type AuditEntry } from "@/lib/api"
import { auditLabel, HIDDEN_DETAIL } from "@/lib/audit"
import { usePages } from "@/lib/use-pages"
import { LoadError } from "./load-error"
import { LoadMore } from "./load-more"
import { SettingsSection } from "./settings-section"

const WHEN = new Intl.DateTimeFormat("pt-BR", {
  dateStyle: "short",
  timeStyle: "medium",
})

function matches(e: AuditEntry, filter: string): boolean {
  return [e.actor, e.tokenName ?? "", auditLabel(e.action), e.target, e.detail ?? ""]
    .join(" ")
    .toLowerCase()
    .includes(filter)
}

/** Últimas ações registradas na plataforma (administradores e auditores). */
export function AuditSection() {
  const list = usePages(["audit"], (cursor) => api.listAudit(cursor), 15_000)
  const [filter, setFilter] = useState("")
  const shown = (list.items ?? []).filter((e) => matches(e, filter.trim().toLowerCase()))

  return (
    <SettingsSection
      id="audit"
      title="Auditoria"
      description="O que cada pessoa e cada agente fez, do mais recente para o mais antigo."
    >
      {list.isPending && <Skeleton className="h-24 w-full" />}
      {list.isError && !list.items && (
        <LoadError what="a auditoria" error={list.error} onRetry={() => void list.refetch()} />
      )}
      {list.items && (
        <>
          <Field className="max-w-xs">
            <FieldLabel htmlFor="audit-filter">Filtrar</FieldLabel>
            <Input
              id="audit-filter"
              type="search"
              placeholder="Pessoa, ação ou sandbox"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
            />
          </Field>
          {shown.length === 0 ? (
            <p className="text-sm text-muted-foreground">
              {filter ? "Nenhuma das ações carregadas corresponde ao filtro." : "Nenhuma ação registrada ainda."}
            </p>
          ) : (
            <div>
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="hidden sm:table-cell">Quando</TableHead>
                    <TableHead className="hidden sm:table-cell">Quem</TableHead>
                    <TableHead>Ação</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {shown.map((e) => (
                    <TableRow key={e.id}>
                      <TableCell className="hidden text-xs whitespace-nowrap text-muted-foreground tabular-nums sm:table-cell">
                        {WHEN.format(new Date(e.at))}
                      </TableCell>
                      <TableCell className="hidden max-w-48 sm:table-cell">
                        <span className="block truncate">{e.actor}</span>
                        {e.tokenName && (
                          <span className="block truncate pt-1 text-xs text-muted-foreground">
                            pelo token {e.tokenName}
                          </span>
                        )}
                      </TableCell>
                      <TableCell className="w-full max-w-0 truncate" title={e.detail}>
                        {auditLabel(e.action)} <span className="font-mono text-xs">{e.target}</span>
                        {e.detail && <span className="font-mono text-xs text-muted-foreground"> {e.detail}</span>}
                        {e.detailHidden && (
                          <p className="truncate pt-1 text-xs text-muted-foreground">{HIDDEN_DETAIL}</p>
                        )}
                        {e.tokenName && (
                          <p className="truncate pt-1 text-xs text-muted-foreground sm:hidden">
                            pelo token {e.tokenName}
                          </p>
                        )}
                        <p className="truncate pt-1 text-xs text-muted-foreground tabular-nums sm:hidden">
                          {e.actor}, {WHEN.format(new Date(e.at))}
                        </p>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
          <LoadMore list={list} label="Ver ações mais antigas" />
        </>
      )}
    </SettingsSection>
  )
}
