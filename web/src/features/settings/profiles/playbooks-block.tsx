import { useState } from "react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { ChevronRightIcon, PlusIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type Playbook, type PlaybookUses, type Profile, type ProfileItem } from "@/lib/api"
import { BLANK_PLAYBOOK, playbookText, usesLabel } from "@/lib/playbooks"
import { savedBy } from "@/lib/profiles"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { DuplicateButton } from "../duplicate/row-menu"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"
import { FileViewer } from "./file-viewer"
import { ItemHistory } from "./item-history"
import type { PlaybookDraft } from "./playbook-editor"
import { useRefreshProfiles } from "./use-refresh-profiles"

interface PlaybooksBlockProps {
  profile: Profile
  onEdit: (draft: PlaybookDraft) => void
  onDuplicate: (playbook: Playbook, from: HTMLElement) => void
}

/** Os pedidos prontos de um perfil. */
export function PlaybooksBlock({ profile, onEdit, onDuplicate }: PlaybooksBlockProps) {
  const { playbooks, canEdit } = profile
  const off = profile.level === "person" && !profile.policy.personalPlaybooks
  return (
    <SettingsGroupBlock
      title="Playbooks"
      action={
        canEdit &&
        !off && (
          <div className="flex gap-2">
            <ExamplesMenu onPick={(playbook) => onEdit({ playbook, example: true })} />
            <Button size="sm" className="pointer-coarse:h-11" onClick={() => onEdit({ playbook: BLANK_PLAYBOOK })}>
              <PlusIcon data-icon="inline-start" />
              Novo playbook
            </Button>
          </div>
        )
      }
    >
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Instruções e skills dizem como o agente trabalha sempre; um playbook é um pedido que alguém escolhe fazer agora.
        {canEdit && " Escolha-o ao criar uma sandbox ou sessão, ou deixe um gatilho ou agendamento segui-lo."}
      </p>
      {off && (
        <p className="max-w-[65ch] text-sm">
          A organização desligou os playbooks pessoais: os seus ficam guardados, mas não dá para usá-los.
        </p>
      )}
      {playbooks.length === 0 && <p className="text-sm text-muted-foreground">Nenhum playbook neste perfil.</p>}
      {playbooks.length > 0 && (
        <ul className="flex flex-col divide-y divide-border border-y border-border">
          {playbooks.map((p) => (
            <PlaybookRow key={p.id} item={p} canEdit={canEdit} off={off} onEdit={onEdit} onDuplicate={onDuplicate} />
          ))}
        </ul>
      )}
    </SettingsGroupBlock>
  )
}

/** Exemplos que a pessoa confere antes de salvar. Nenhum existe até ela querer. */
function ExamplesMenu({ onPick }: { onPick: (playbook: Playbook) => void }) {
  const [open, setOpen] = useState(false)
  const examples = useQuery({
    queryKey: queryKeys.playbookExamples,
    queryFn: () => api.listPlaybookExamples(),
    enabled: open,
  })
  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger render={<Button variant="outline" size="sm" className="pointer-coarse:h-11" />}>
        Exemplos
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-72 max-w-[calc(100vw-2rem)]">
        {examples.isPending && <DropdownMenuItem disabled>Carregando…</DropdownMenuItem>}
        {examples.isError && (
          <DropdownMenuItem closeOnClick={false} onClick={() => void examples.refetch()}>
            Não foi possível carregar. Tentar de novo
          </DropdownMenuItem>
        )}
        {examples.data?.map((p) => (
          <DropdownMenuItem
            key={p.name}
            className="flex-col items-start gap-0.5 pointer-coarse:min-h-11"
            onClick={() => onPick(p)}
          >
            <span className="font-medium">{p.name}</span>
            <span className="text-xs text-muted-foreground">{p.description}</span>
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

interface PlaybookRowProps extends Omit<PlaybooksBlockProps, "profile"> {
  item: ProfileItem
  canEdit: boolean
  /** As regras não aceitam os pessoais: dá para ler e excluir. */
  off: boolean
}

function PlaybookRow(props: PlaybookRowProps) {
  const { item } = props
  const [open, setOpen] = useState(false)
  return (
    <li>
      <Collapsible open={open} onOpenChange={setOpen}>
        <CollapsibleTrigger className="group flex w-full items-start gap-2 rounded-md py-2 text-left outline-none hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:min-h-11">
          <ChevronRightIcon
            aria-hidden
            className="mt-0.5 size-4 shrink-0 text-muted-foreground transition-transform group-data-panel-open:rotate-90 motion-reduce:transition-none"
          />
          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="flex flex-wrap items-baseline justify-between gap-x-3">
              <span className="text-sm font-medium break-words">{item.name}</span>
              <span className="text-xs text-muted-foreground tabular-nums">{usesLabel(item)}</span>
            </span>
            {item.description && (
              <span className="line-clamp-2 text-sm break-words text-muted-foreground">{item.description}</span>
            )}
          </span>
        </CollapsibleTrigger>
        <CollapsibleContent>
          <PlaybookDetail {...props} />
        </CollapsibleContent>
      </Collapsible>
    </li>
  )
}

function PlaybookDetail({ item, canEdit, off, onEdit, onDuplicate }: PlaybookRowProps) {
  const refresh = useRefreshProfiles()
  const detail = useQuery({ queryKey: queryKeys.profileItem(item.id), queryFn: () => api.getProfileItem(item.id) })
  const uses = useQuery({ queryKey: queryKeys.playbookUses(item.id), queryFn: () => api.getPlaybookUses(item.id) })
  const remove = useMutation({
    mutationFn: () => api.deleteProfileItem(item.id),
    onSuccess: refresh,
    onError: toastError("Não foi possível excluir o playbook"),
  })
  const playbook = detail.data?.playbook
  const inUse = uses.data ? uses.data.uses.length + uses.data.others : 0
  return (
    <div className="flex flex-col gap-3 pb-4 pl-6">
      <p className="text-xs text-muted-foreground">
        <span className="inline-block first-letter:uppercase">{savedBy(item)}</span>
      </p>
      {detail.isPending && <Skeleton className="h-32 w-full" />}
      {detail.isError && <LoadError what="o playbook" error={detail.error} onRetry={() => void detail.refetch()} />}
      {playbook && <FileViewer files={{ [item.name]: playbookText(playbook) }} />}
      {uses.isError && <LoadError what="onde ele está em uso" error={uses.error} onRetry={() => void uses.refetch()} />}
      {uses.data && inUse > 0 && <UsesList uses={uses.data} current={item.version} />}
      <ItemHistory item={item} canEdit={canEdit && !off} />
      {canEdit && (
        <div className="flex items-center gap-1">
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={!playbook || off}
            onClick={() => playbook && onEdit({ item: detail.data, playbook })}
          >
            Editar
          </Button>
          <DuplicateButton
            text
            name={`o playbook ${item.name}`}
            disabled={!playbook || off}
            onDuplicate={(from) => playbook && onDuplicate(playbook, from)}
          />
          <ConfirmDeleteButton
            label={`Excluir o playbook ${item.name}`}
            title={`Excluir o playbook ${item.name}?`}
            description={
              inUse > 0
                ? `Em uso em ${placesLabel(inUse)}: ${namesOf(uses.data!)}. ${inUse === 1 ? "Continua com a versão que já tem" : "Continuam com a versão que já têm"}, mas sem versões novas. O histórico vai junto, e não dá para desfazer.`
                : "O histórico vai junto, e não dá para desfazer. As tarefas em curso não mudam."
            }
            confirmLabel="Excluir"
            // Sem saber onde está em uso, a pessoa confirmaria no escuro.
            disabled={remove.isPending || !uses.data}
            onConfirm={() => remove.mutate()}
          />
        </div>
      )}
    </div>
  )
}

const placesLabel = (n: number) => (n === 1 ? "1 gatilho ou agendamento" : `${n} gatilhos ou agendamentos`)

const placeName = (u: PlaybookUses["uses"][number]) => u.name || u.repoUrl.replace(/^https:\/\//, "")

function namesOf({ uses, others }: PlaybookUses): string {
  const hidden = others > 0 ? [others === 1 ? "1 que você não vê" : `${others} que você não vê`] : []
  return [...uses.map(placeName), ...hidden].join(", ")
}

function UsesList({ uses, current }: { uses: PlaybookUses; current: number }) {
  return (
    <div className="flex flex-col gap-1">
      <h4 className="text-xs font-medium">Roda sozinho em</h4>
      <ul className="flex flex-col gap-0.5 text-sm">
        {uses.uses.map((u) => (
          <li key={u.id} className="break-words">
            {placeName(u)}{" "}
            <span className="text-muted-foreground">
              · {u.schedule ? "agendamento" : "gatilho"}, na versão {u.version}
              {u.version < current && " (há uma mais nova)"}
            </span>
          </li>
        ))}
        {uses.others > 0 && (
          <li className="text-muted-foreground">
            {uses.others === 1 ? "Mais 1 que você não vê." : `Mais ${uses.others} que você não vê.`}
          </li>
        )}
      </ul>
    </div>
  )
}
