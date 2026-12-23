import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { api, type BlueprintProposal } from "@/lib/api"
import { diffLines, type DiffLine } from "@/lib/blueprint-files"
import { TestRepoNote } from "./blueprint-upkeep"
import { LoadError } from "./load-error"
import { SettingsGroupBlock } from "./settings-section"
import { useProposals } from "./use-proposals"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Blueprints propostos pelo agente. Só aparece quando há algo a decidir. */
export function ProposalsBlock() {
  const list = useProposals()
  if (list.isError) {
    return <LoadError what="as propostas dos agentes" error={list.error} onRetry={() => void list.refetch()} />
  }
  if (!list.data?.length) {
    return null
  }
  return (
    <SettingsGroupBlock title="Aguardando sua aprovação">
      <ul className="flex flex-col divide-y divide-border border-y border-border">
        {list.data.map((p) => (
          <ProposalItem key={p.id} proposal={p} />
        ))}
      </ul>
    </SettingsGroupBlock>
  )
}

function ProposalItem({ proposal }: { proposal: BlueprintProposal }) {
  const queryClient = useQueryClient()
  const refresh = () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: queryKeys.proposals }),
      queryClient.invalidateQueries({ queryKey: queryKeys.blueprints }),
    ])
  const { blueprintId = "" } = proposal
  const upkeep = useQuery({
    queryKey: queryKeys.upkeep(blueprintId),
    queryFn: () => api.getUpkeep(blueprintId),
    enabled: !!blueprintId,
  }).data
  const approve = useMutation({
    mutationFn: () => api.approveProposal(proposal.id, upkeep?.repoUrl),
    onSuccess: (bp) =>
      toast.success(proposal.blueprintId ? `Mudança em "${bp.name}" aprovada` : `Blueprint "${bp.name}" criado`, {
        description: proposal.dockerfile
          ? "Vale para sandboxes novas quando a imagem ficar pronta."
          : "Já pode ser escolhido em Nova sandbox.",
      }),
    onError: toastError("Não foi possível aprovar a proposta"),
    onSettled: refresh,
  })
  const reject = useMutation({
    mutationFn: () => api.rejectProposal(proposal.id),
    onError: toastError("Não foi possível recusar a proposta"),
    onSettled: refresh,
  })
  const busy = approve.isPending || reject.isPending
  return (
    <li className="flex flex-col gap-3 py-4">
      <div className="flex flex-col gap-1">
        <span className="text-sm font-medium break-words">
          {proposal.blueprintId ? `Mudança em ${proposal.name}` : proposal.name}
        </span>
        {proposal.description && (
          <p className="max-w-[65ch] text-sm break-words text-muted-foreground">{proposal.description}</p>
        )}
        <p className="text-xs text-muted-foreground">
          Proposto pelo agente em <span className="font-mono">{proposal.sandboxId}</span>
        </p>
      </div>
      {proposal.context && (
        <ReviewText label="Instruções que todo agente deste blueprint vai receber" text={proposal.context} />
      )}
      {proposal.setup && (
        <ReviewText label="Script que roda sempre que uma sandbox deste blueprint inicia" text={proposal.setup} />
      )}
      {proposal.blueprintId && <ChangeReview id={proposal.blueprintId} proposal={proposal} />}
      <p className="max-w-[65ch] text-xs text-muted-foreground">
        {proposal.blueprintId
          ? "Aprovar salva uma versão nova do blueprint, usada pelas próximas sandboxes de quem o escolher."
          : "Aprovar copia o workspace da sandbox como está agora e o deixa disponível para toda a organização, ou só para o time, se a sandbox for de um."}
      </p>
      <TestRepoNote upkeep={upkeep} when="Ao aprovar" />
      <div className="flex gap-2">
        <Button size="sm" className="pointer-coarse:h-11" disabled={busy} onClick={() => approve.mutate()}>
          {approve.isPending && <Spinner data-icon="inline-start" />}
          {proposal.blueprintId ? "Aprovar mudança" : approve.isPending ? "Copiando…" : "Aprovar e criar"}
        </Button>
        <Button
          variant="ghost"
          size="sm"
          className="pointer-coarse:h-11"
          disabled={busy}
          onClick={() => reject.mutate()}
        >
          Recusar
        </Button>
      </div>
    </li>
  )
}

/** Texto do agente mostrado por inteiro: é o que a pessoa está aprovando. */
function ReviewText({ label, text }: { label: string; text: string }) {
  return (
    <div className="flex flex-col gap-1.5">
      <p className="text-xs text-muted-foreground">{label}:</p>
      <pre
        className="max-h-64 overflow-auto rounded-md bg-muted px-3 py-2 font-mono text-xs break-words whitespace-pre-wrap"
        tabIndex={0}
        aria-label={label}
      >
        {text}
      </pre>
    </div>
  )
}

/** O que muda nos arquivos do blueprint se a proposta for aprovada. */
function ChangeReview({ id, proposal }: { id: string; proposal: BlueprintProposal }) {
  const current = useQuery({ queryKey: queryKeys.blueprint(id), queryFn: () => api.getBlueprint(id) })
  if (current.isError) {
    return <LoadError what="o blueprint atual" error={current.error} onRetry={() => void current.refetch()} />
  }
  if (!current.data) {
    return <Spinner />
  }
  return (
    <>
      <Diff name="devcontainer.json" before={current.data.devcontainer} after={proposal.devcontainer ?? ""} />
      <Diff name="Dockerfile" before={current.data.dockerfile} after={proposal.dockerfile ?? ""} />
    </>
  )
}

const DIFF_STYLE: Record<DiffLine["kind"], { sign: string; className: string }> = {
  same: { sign: " ", className: "" },
  added: { sign: "+", className: "bg-success/15" },
  removed: { sign: "-", className: "bg-destructive/15" },
}

function Diff({ name, before, after }: { name: string; before: string; after: string }) {
  const lines = diffLines(before, after)
  if (lines.every((l) => l.kind === "same")) {
    return null
  }
  return (
    <div className="flex flex-col gap-1.5">
      <p className="font-mono text-xs text-muted-foreground">{name}</p>
      <pre
        className="max-h-80 overflow-auto rounded-md bg-muted py-2 font-mono text-xs"
        tabIndex={0}
        aria-label={`Mudanças em ${name}`}
      >
        {lines.map((l, i) => (
          <div key={i} className={`px-3 break-words whitespace-pre-wrap ${DIFF_STYLE[l.kind].className}`}>
            {DIFF_STYLE[l.kind].sign} {l.text}
          </div>
        ))}
      </pre>
    </div>
  )
}
