import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { api, type BlueprintProposal } from "@/lib/api"
import { LoadError } from "./load-error"
import { SettingsGroupBlock } from "./settings-section"
import { useProposals } from "./use-proposals"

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
      queryClient.invalidateQueries({ queryKey: ["blueprint-proposals"] }),
      queryClient.invalidateQueries({ queryKey: ["blueprints"] }),
    ])
  const approve = useMutation({
    mutationFn: () => api.approveProposal(proposal.id),
    onSuccess: (bp) =>
      toast.success(`Blueprint "${bp.name}" criado`, { description: "Já pode ser escolhido em Nova sandbox." }),
    onError: (err) => toast.error("Não foi possível criar o blueprint", { description: err.message }),
    onSettled: refresh,
  })
  const reject = useMutation({
    mutationFn: () => api.rejectProposal(proposal.id),
    onError: (err) => toast.error("Não foi possível recusar a proposta", { description: err.message }),
    onSettled: refresh,
  })
  const busy = approve.isPending || reject.isPending
  return (
    <li className="flex flex-col gap-3 py-4">
      <div className="flex flex-col gap-1">
        <span className="text-sm font-medium break-words">{proposal.name}</span>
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
      <p className="max-w-[65ch] text-xs text-muted-foreground">
        Aprovar copia o workspace da sandbox como está agora e o deixa disponível para toda a equipe.
      </p>
      <div className="flex gap-2">
        <Button size="sm" className="pointer-coarse:h-11" disabled={busy} onClick={() => approve.mutate()}>
          {approve.isPending && <Spinner data-icon="inline-start" />}
          {approve.isPending ? "Copiando…" : "Aprovar e criar"}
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
