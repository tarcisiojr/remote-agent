import { useId, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { useMe } from "@/features/auth/auth-gate"
import { AccountField, RepoBlocked } from "@/features/connections/account-field"
import { useAccountChoice } from "@/features/connections/use-connections"
import { BlueprintField, SizeField, TeamBudgetNote, useSizeChoice } from "@/features/sandboxes/creation-fields"
import { RunningLimitNote } from "@/features/sandboxes/running-limit"
import { LoadError } from "@/features/settings/load-error"
import { TeamField } from "@/features/teams/team-field"
import { api, type ApiError, type ReceivedHandoff } from "@/lib/api"
import { AUTO_BLUEPRINT, mayKeepBranch } from "@/lib/blueprint-choice"
import { queryKeys } from "@/lib/query-keys"
import { runningLimit } from "@/lib/running-limit"
import { untilText } from "@/lib/sharing"
import { SummaryText } from "./summary-text"
import { useReceivedHandoffs } from "./use-handoffs"

const GONE = "Esta oferta não vale mais."

/** A oferta recebida: o que a outra pessoa passa e as escolhas da sandbox nova. */
export function AcceptDialog({ handoffId, onClose }: { handoffId: string | null; onClose: () => void }) {
  return (
    <Dialog open={handoffId !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-lg">
        {handoffId && <AcceptBody key={handoffId} id={handoffId} onClose={onClose} />}
      </DialogContent>
    </Dialog>
  )
}

function AcceptBody({ id, onClose }: { id: string; onClose: () => void }) {
  const received = useReceivedHandoffs()
  const handoff = received.data?.find((h) => h.id === id)
  if (handoff) return <AcceptForm handoff={handoff} onClose={onClose} />
  return (
    <>
      <DialogHeader>
        <DialogTitle>Trabalho recebido</DialogTitle>
        {received.isSuccess && (
          <DialogDescription>
            {GONE} Ela pode ter sido cancelada ou vencido; quem passou o trabalho pode oferecer de novo.
          </DialogDescription>
        )}
      </DialogHeader>
      {received.isPending && (
        <p role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
          <Spinner /> Carregando…
        </p>
      )}
      {received.isError && <LoadError what="a oferta" error={received.error} onRetry={() => void received.refetch()} />}
    </>
  )
}

/** O Select mostra o valor vazio como campo por preencher. */
const PERSONAL = "personal"

function AcceptForm({ handoff, onClose }: { handoff: ReceivedHandoff; onClose: () => void }) {
  const field = useId()
  const me = useMe()
  const queryClient = useQueryClient()
  const { teams } = handoff
  const [blueprint, setBlueprint] = useState(AUTO_BLUEPRINT)
  const [teamId, setTeamId] = useState(teams?.[0] ?? "")
  const blueprints = useQuery({ queryKey: queryKeys.blueprints, queryFn: () => api.listBlueprints() })
  const account = useAccountChoice(handoff.repoUrl, "", teamId)
  const size = useSizeChoice(teamId)
  const teamName = (id: string) => me.teams.find((t) => t.id === id)?.name ?? id

  const settle = () => queryClient.invalidateQueries({ queryKey: queryKeys.receivedHandoffs })
  const accept = useMutation({
    mutationFn: () =>
      api.acceptHandoff(handoff.id, {
        blueprint,
        connectionId: account.picked,
        teamId: teamId || undefined,
        size: size.requested,
      }),
    onSuccess: async () => {
      onClose()
      toast.success(`Criando a sandbox de ${handoff.title}`, {
        description: "Ela aparece na lista. A primeira sessão pode começar com o resumo.",
      })
      await Promise.all([settle(), queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes })])
    },
    onError: (err: Error) => (err as ApiError).code === "not_found" && settle(),
  })
  const refuse = useMutation({
    mutationFn: () => api.refuseHandoff(handoff.id),
    onSuccess: () => {
      onClose()
      toast.success("Trabalho recusado", { description: `${handoff.ownerName} recebe o aviso.` })
    },
    onSettled: settle,
  })
  const pending = accept.isPending || refuse.isPending
  const running = runningLimit(accept.error)
  const failure = running ? null : (accept.error ?? refuse.error)

  return (
    <form
      className="flex min-w-0 flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (!account.undecided && !account.blocked && !pending) accept.mutate()
      }}
    >
      <DialogHeader>
        <DialogTitle className="pr-8 leading-snug text-balance">
          {handoff.ownerName} quer passar este trabalho para você
        </DialogTitle>
        <DialogDescription className="text-pretty">
          Aceitar cria uma sandbox sua, com as suas contas e os seus limites. A oferta vale até{" "}
          {untilText(handoff.expiresAt, new Date())}.
        </DialogDescription>
      </DialogHeader>
      <section aria-labelledby={`${field}-summary`} className="flex min-w-0 flex-col gap-2">
        <h3 id={`${field}-summary`} className="font-medium wrap-anywhere">
          {handoff.title}
        </h3>
        <SummaryText text={handoff.summary} label={`Resumo de ${handoff.ownerName}`} />
        <p className="text-sm wrap-anywhere text-muted-foreground">
          <span className="font-mono">
            {handoff.repoUrl.replace(/^https:\/\//, "")} @ {handoff.branch}
          </span>{" "}
          em <span className="font-mono">{handoff.commit.slice(0, 7)}</span>. Você recebe a versão mais nova do branch.
        </p>
      </section>
      <FieldGroup className="gap-4 border-t border-border pt-4">
        <BlueprintField id={`${field}-blueprint`} value={blueprint} onChange={setBlueprint} />
        {!blueprints.isPending && mayKeepBranch(blueprint, handoff.repoUrl, blueprints.data) && (
          <p className="-mt-2 text-sm text-pretty">
            {blueprint === AUTO_BLUEPRINT
              ? "O automático pode usar um blueprint salvo. Se ele traz outro repositório ou mudanças não commitadas, o branch pode não ser usado."
              : "Se este blueprint já traz outro repositório ou mudanças não commitadas, o branch pode não ser usado."}
          </p>
        )}
        {account.blocked ? (
          <RepoBlocked reason={account.blocked} />
        ) : (
          account.missing && (
            <p className="text-sm text-pretty">
              Você não tem conta de código neste servidor: só dá para clonar se o repositório for público. Conecte a sua
              em Configurações, Contas de código. A oferta continua aqui.
            </p>
          )
        )}
        <AccountField id={`${field}-account`} choice={account} />
        {!teams ? (
          <TeamField
            id={`${field}-team`}
            help="O time vê que ela existe, e os maintainers podem suspender e apagar. O terminal continua só seu."
            risk="Neste time, eles também retomam a sandbox."
            value={teamId}
            onChange={setTeamId}
          />
        ) : teams.length > 1 ? (
          <Field>
            <FieldLabel htmlFor={`${field}-team`}>Quem vê</FieldLabel>
            <OptionSelect
              id={`${field}-team`}
              options={teams.map((t) => ({ value: t || PERSONAL, label: t ? `Time ${teamName(t)}` : "Só eu" }))}
              value={teamId || PERSONAL}
              onChange={(v) => setTeamId(v === PERSONAL ? "" : v)}
            />
          </Field>
        ) : (
          <FieldDescription>
            {teamId
              ? `Fica no time ${teamName(teamId)}, como a de ${handoff.ownerName}.`
              : "O conteúdo é de um time de que você não faz parte: a sandbox fica só com você."}
          </FieldDescription>
        )}
        <TeamBudgetNote budget={size.budget} personal={!teams || teams.includes("")} />
        <SizeField id={`${field}-size`} choice={size} />
        {running && <RunningLimitNote limit={running} pending={accept.isPending} onFreed={() => accept.mutate()} />}
        {failure && <FieldError className="first-letter:uppercase">{failure.message.replace(/\.$/, "")}.</FieldError>}
        <p className="text-sm text-pretty">
          O código do branch vai rodar com as suas contas. Aceite se confia em quem enviou.
        </p>
      </FieldGroup>
      <DialogFooter>
        <Button
          type="button"
          variant="outline"
          className="pointer-coarse:h-11"
          disabled={pending}
          onClick={() => refuse.mutate()}
        >
          {refuse.isPending && <Spinner data-icon="inline-start" />}
          Recusar
        </Button>
        <Button
          type="submit"
          className="pointer-coarse:h-11"
          disabled={account.undecided || !!account.blocked || pending}
        >
          {accept.isPending && <Spinner data-icon="inline-start" />}
          Aceitar e criar sandbox
        </Button>
      </DialogFooter>
    </form>
  )
}
