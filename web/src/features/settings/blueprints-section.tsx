import { useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CircleAlertIcon, OctagonXIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useMe } from "@/features/auth/auth-gate"
import { api, type Blueprint } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { BlueprintEditor } from "./blueprint-editor"
import { ConfirmDialog } from "./confirm-delete-button"
import { RowMenu } from "./duplicate/row-menu"
import { LoadError } from "./load-error"
import { ProposalsBlock } from "./proposals-block"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Blueprints salvos pelas pessoas, os dos times e os do catálogo da empresa. */
export function BlueprintsSection() {
  const me = useMe()
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState<string | null>(null)
  const list = useQuery({
    queryKey: queryKeys.blueprints,
    queryFn: () => api.listBlueprints(),
  })
  const remove = useMutation({
    mutationFn: (id: string) => api.deleteBlueprint(id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.blueprints }),
    onError: toastError("Não foi possível apagar o blueprint"),
  })
  const duplicate = useMutation({
    mutationFn: (id: string) => api.duplicateBlueprint(id),
    onSuccess: async (copy) => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.blueprints })
      setEditing(copy.id)
    },
    onError: toastError("Não foi possível duplicar"),
  })
  const rowActions = (b: Blueprint, removeHelp?: string) => (
    <RowMenu
      name={`blueprint ${b.name}`}
      removeDisabled={remove.isPending}
      duplicateDisabled={duplicate.isPending}
      onDuplicate={() => duplicate.mutate(b.id)}
      remove={
        removeHelp && allows(b, "blueprint:delete")
          ? (open, setOpen) => (
              <ConfirmDialog
                open={open}
                onOpenChange={setOpen}
                title={`Apagar ${b.name}?`}
                description={removeHelp}
                confirmLabel="Apagar"
                onConfirm={() => remove.mutate(b.id)}
              />
            )
          : undefined
      }
    />
  )
  const all = list.data ?? []
  const catalog = all.filter((b) => b.source !== "snapshot")
  const saved = all.filter((b) => b.source === "snapshot" && !b.private)
  const personal = all.filter((b) => b.private && !b.teamId)
  const byAgents = personal.filter((b) => b.repo)
  const onlyMine = personal.filter((b) => !b.repo)
  const ofTeams = all.filter((b) => b.teamId)
  const teamName = (b: Blueprint) => me.teams.find((t) => t.id === b.teamId)?.name

  if (editing) {
    return <BlueprintEditor key={editing} id={editing} onClose={() => setEditing(null)} onOpen={setEditing} />
  }
  return (
    <SettingsSection
      id="blueprints"
      title="Blueprints"
      description="Ponto de partida das sandboxes: o que já vem instalado e qual agente as sessões abrem."
    >
      <ProposalsBlock />
      {list.isPending && <Skeleton className="h-8 w-full" />}
      {list.isError && <LoadError what="os blueprints" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isSuccess && (
        <>
          <SettingsGroupBlock title="Preparados pelos agentes">
            <p className="max-w-[65ch] text-sm text-muted-foreground">
              {byAgents.length === 0
                ? "Nenhum ainda. Ao terminar uma tarefa, o agente pode guardar o ambiente pronto para as próximas sandboxes do mesmo repositório."
                : "Só você os vê. Com o blueprint em Automático, as sandboxes do repositório partem do que o agente escolheu. Para compartilhar um com a organização, duplique."}
            </p>
            {byAgents.length > 0 && (
              <BlueprintList
                items={byAgents}
                onOpen={setEditing}
                removeHelp="As próximas sandboxes automáticas do repositório voltam ao padrão do catálogo. As sandboxes em uso precisam ser apagadas antes."
                rowActions={rowActions}
              />
            )}
          </SettingsGroupBlock>
          {onlyMine.length > 0 && (
            <SettingsGroupBlock title="Só seus">
              <p className="max-w-[65ch] text-sm text-muted-foreground">
                Eram de um time que não existe mais ou de que você saiu.
              </p>
              <BlueprintList
                items={onlyMine}
                onOpen={setEditing}
                removeHelp="Só você o usa. As sandboxes em uso precisam ser apagadas antes."
                rowActions={rowActions}
              />
            </SettingsGroupBlock>
          )}
          {ofTeams.length > 0 && (
            <SettingsGroupBlock title="Dos seus times">
              <BlueprintList
                items={ofTeams}
                note={(b) => `Time ${teamName(b)}`}
                onOpen={setEditing}
                removeHelp="O blueprint deixa de existir para todo o time. As sandboxes em uso precisam ser apagadas antes."
                rowActions={rowActions}
              />
            </SettingsGroupBlock>
          )}
          <SettingsGroupBlock title="Abertos a toda a organização">
            {saved.length === 0 ? (
              <p className="max-w-[65ch] text-sm text-muted-foreground">
                Nenhum ainda. Peça ao agente, em qualquer sessão: “prepare este projeto e proponha um blueprint”. Se a
                sandbox já está pronta, use “Salvar como blueprint” no menu dela.
              </p>
            ) : (
              <BlueprintList
                items={saved}
                onOpen={setEditing}
                removeHelp="O blueprint deixa de existir para toda a organização. As sandboxes em uso precisam ser apagadas antes."
                rowActions={rowActions}
              />
            )}
          </SettingsGroupBlock>
          <SettingsGroupBlock title="Catálogo da empresa">
            <BlueprintList items={catalog} onOpen={setEditing} rowActions={rowActions} />
          </SettingsGroupBlock>
        </>
      )}
    </SettingsSection>
  )
}

const ATTENTION: Record<NonNullable<Blueprint["attention"]>, string> = {
  rejected: "A última versão não vale",
  paused: "Manutenção pausada",
}

function BlueprintList({
  items,
  note,
  onOpen,
  removeHelp,
  rowActions,
}: {
  items: Blueprint[]
  /** Linha extra de cada blueprint. */
  note?: (b: Blueprint) => string
  onOpen: (id: string) => void
  /** O que se perde ao apagar; sem ele, não dá para apagar por aqui. */
  removeHelp?: string
  rowActions: (b: Blueprint, removeHelp?: string) => ReactNode
}) {
  return (
    <ul className="flex flex-col divide-y divide-border border-y border-border">
      {items.map((b) => (
        <li key={b.id} className="flex min-h-11 items-center gap-3 py-2">
          <div className="flex min-w-0 flex-1 flex-col">
            <span className="truncate text-sm">{b.name}</span>
            {note && <span className="truncate text-xs text-muted-foreground">{note(b)}</span>}
            {b.repo && <span className="truncate font-mono text-xs text-muted-foreground">{b.repo}</span>}
            {b.description && <span className="text-xs text-muted-foreground">{b.description}</span>}
            {b.blocked && (
              <span className="flex gap-1.5 text-xs text-destructive">
                <OctagonXIcon aria-hidden className="mt-px size-3.5 shrink-0" />
                {b.blocked}
              </span>
            )}
            {b.attention && (
              <span className="flex gap-1.5 text-xs">
                <CircleAlertIcon aria-hidden className="mt-px size-3.5 shrink-0 text-warning" />
                {ATTENTION[b.attention]}
              </span>
            )}
          </div>
          {b.sessionInit && <span className="shrink-0 font-mono text-xs text-muted-foreground">{b.sessionInit}</span>}
          <Button
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={`Abrir blueprint ${b.name}`}
            onClick={() => onOpen(b.id)}
          >
            Abrir
          </Button>
          {rowActions(b, removeHelp)}
        </li>
      ))}
    </ul>
  )
}
