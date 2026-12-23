import { useId, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ClockIcon, RefreshCwIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import type { SandboxView } from "@/features/sessions/model"
import { LoadError } from "@/features/settings/load-error"
import { useColleagues } from "@/features/teams/use-colleagues"
import { api, type ApiError, type HandoffOffer, type WorkspaceChanges } from "@/lib/api"
import { branchProblem, draftSummary, MAX_SUMMARY, unsentText } from "@/lib/handoff"
import { queryKeys } from "@/lib/query-keys"
import { repoName } from "@/lib/repo-rule"
import { untilText } from "@/lib/sharing"
import { toastError } from "@/lib/toast-error"
import { useHandoff } from "./use-handoffs"

const BY_EMAIL = "email"
/** Recusas que dizem que o workspace mudou desde a última consulta. */
const STALE = new Set(["branch_changed", "branch_not_sent", "unsent_work"])

/** Oferece o trabalho da sandbox a outra pessoa, ou mostra a oferta que espera resposta. */
export function HandoffDialog({
  sandbox,
  open,
  onOpenChange,
}: {
  sandbox: SandboxView
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>Passar adiante</DialogTitle>
          <DialogDescription className="text-pretty">
            A pessoa continua numa sandbox dela, a partir do branch. A sua continua com você.
          </DialogDescription>
        </DialogHeader>
        <HandoffBody sandbox={sandbox} />
      </DialogContent>
    </Dialog>
  )
}

function Loading() {
  return (
    <p role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
      <Spinner /> Carregando…
    </p>
  )
}

function HandoffBody({ sandbox }: { sandbox: SandboxView }) {
  const handoff = useHandoff(sandbox.id)
  const { blocked, offer } = handoff.data ?? {}
  // Só depois de saber que não há oferta: a consulta acorda a sandbox à toa.
  const asks = handoff.isSuccess && !blocked && !offer && sandbox.state === "running"
  const changes = useQuery({
    queryKey: queryKeys.changes(sandbox.id),
    queryFn: () => api.getChanges(sandbox.id),
    enabled: asks,
    staleTime: 0,
  })
  if (handoff.isError) {
    return <LoadError what="a oferta" error={handoff.error} onRetry={() => void handoff.refetch()} />
  }
  if (!handoff.data) return <Loading />
  if (offer) return <PendingOffer sandboxId={sandbox.id} offer={offer} />
  if (blocked) return <p className="text-sm text-pretty">{blocked}</p>
  if (sandbox.state !== "running") {
    return <p className="text-sm text-pretty">Retome a sandbox: só ela sabe o que já foi enviado.</p>
  }
  if (changes.isError && !changes.data) {
    return <LoadError what="o branch" error={changes.error} onRetry={() => void changes.refetch()} />
  }
  if (!changes.data || !changes.isFetchedAfterMount) return <Loading />
  return (
    <OfferForm
      sandbox={sandbox}
      changes={changes.data}
      outside={handoff.data.policy.outsideTeam.value}
      checking={changes.isFetching}
      onCheck={() => void changes.refetch()}
    />
  )
}

function PendingOffer({ sandboxId, offer }: { sandboxId: string; offer: HandoffOffer }) {
  const queryClient = useQueryClient()
  const cancel = useMutation({
    mutationFn: () => api.cancelHandoff(sandboxId),
    onSuccess: () => toast.success("Oferta cancelada"),
    onError: toastError("Não foi possível cancelar a oferta"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.handoff(sandboxId) }),
  })
  return (
    <>
      <div className="flex gap-2 text-sm">
        <ClockIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
        <div className="flex min-w-0 flex-col gap-1">
          <p title={offer.email}>
            Esperando a resposta de {offer.name}, até {untilText(offer.expiresAt, new Date())}.
          </p>
          <p className="wrap-anywhere text-muted-foreground">
            Branch{" "}
            <span className="font-mono">
              {offer.branch} em {offer.commit.slice(0, 7)}
            </span>
          </p>
          <p className="text-pretty text-muted-foreground">
            O que você enviar a este branch até lá também vai. Depois, o git recusa o envio de quem estiver atrás do
            outro.
          </p>
        </div>
      </div>
      <DialogFooter>
        <Button
          type="button"
          variant="outline"
          className="pointer-coarse:h-11"
          disabled={cancel.isPending}
          onClick={() => cancel.mutate()}
        >
          {cancel.isPending && <Spinner data-icon="inline-start" />}
          Cancelar oferta
        </Button>
      </DialogFooter>
    </>
  )
}

function OfferForm({
  sandbox,
  changes,
  outside,
  checking,
  onCheck,
}: {
  sandbox: SandboxView
  changes: WorkspaceChanges
  /** A política deixa passar a quem não divide um time com a pessoa. */
  outside: boolean
  checking: boolean
  onCheck: () => void
}) {
  const id = useId()
  const queryClient = useQueryClient()
  const { colleagues, isPending, isError } = useColleagues(
    [sandbox.teamId, sandbox.originTeam].filter((t): t is string => !!t)
  )
  const who = [
    ...colleagues.map((m) => ({ value: m.email, label: m.name })),
    ...(outside ? [{ value: BY_EMAIL, label: "Outra pessoa, pelo e-mail" }] : []),
  ]
  const [chosen, setChosen] = useState("")
  const [typed, setTyped] = useState("")
  const [summary, setSummary] = useState(() => draftSummary(sandbox.title ?? "", changes))
  // Vale para o que a pessoa viu: se o que falta enviar mudar, ela confirma de novo.
  const [accepted, setAccepted] = useState("")
  // Uma pessoa só para escolher já vem escolhida.
  const target = chosen || (who.length === 1 ? who[0].value : "")
  const email = target === BY_EMAIL ? typed.trim() : target

  const problem = branchProblem(changes)
  const unsent = problem ? null : unsentText(changes.unsent)
  const leaves = unsent !== null && accepted === unsent
  const working = sandbox.sessions.some((s) => s.input === "busy")
  const ready = !!email && summary.trim() !== "" && !problem && (unsent === null || leaves)

  const offer = useMutation({
    mutationFn: () =>
      api.offerHandoff(sandbox.id, {
        email,
        branch: changes.branch ?? "",
        commit: changes.sent ?? "",
        summary,
        leaveUnsent: leaves || undefined,
      }),
    onSuccess: (made) => {
      toast.success(`Oferta enviada a ${made.name}`)
      return queryClient.invalidateQueries({ queryKey: queryKeys.handoff(sandbox.id) })
    },
    onError: (err: Error) => {
      const { code } = err as ApiError
      if (STALE.has(code)) onCheck()
      if (code === "handoff_pending") void queryClient.invalidateQueries({ queryKey: queryKeys.handoff(sandbox.id) })
    },
  })

  if (isPending) return <Loading />
  if (who.length === 0) {
    return (
      <p className="text-sm text-pretty text-muted-foreground">
        {isError
          ? "Não foi possível carregar as pessoas do time. Feche e tente de novo."
          : "Só quem divide um time com você pode receber este trabalho, e não há ninguém para escolher."}
      </p>
    )
  }
  return (
    <form
      className="flex min-w-0 flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (ready && !offer.isPending) offer.mutate()
      }}
    >
      <FieldGroup className="gap-4">
        <Field>
          <FieldLabel htmlFor={`${id}-who`}>Para quem</FieldLabel>
          <OptionSelect
            id={`${id}-who`}
            options={who}
            value={target}
            placeholder="Escolha uma pessoa"
            onChange={setChosen}
          />
        </Field>
        {target === BY_EMAIL && (
          <Field>
            <FieldLabel htmlFor={`${id}-email`}>E-mail</FieldLabel>
            <Input
              id={`${id}-email`}
              type="email"
              autoComplete="off"
              className="pointer-coarse:h-11"
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
            />
          </Field>
        )}
        <section aria-labelledby={`${id}-branch`} className="flex min-w-0 flex-col gap-1.5">
          <div className="flex min-h-7 items-center justify-between gap-2">
            <h3 id={`${id}-branch`} className="text-sm font-medium">
              Branch
            </h3>
            {(problem || unsent) && (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="-mr-2 pointer-coarse:h-11"
                disabled={checking}
                onClick={onCheck}
              >
                {checking ? <Spinner data-icon="inline-start" /> : <RefreshCwIcon data-icon="inline-start" />}
                Conferir de novo
              </Button>
            )}
          </div>
          {changes.branch && changes.branch !== "HEAD" && (
            <p className="font-mono text-sm wrap-anywhere">
              {changes.branch}
              {changes.sent && <span className="text-muted-foreground"> em {changes.sent.slice(0, 7)}</span>}
            </p>
          )}
          {problem ? (
            <FieldError>{problem}</FieldError>
          ) : (
            <FieldDescription>
              Vai tudo o que já foi enviado a ele. Não vão: a conversa, as suas contas, as variáveis e os arquivos fora
              do git.
            </FieldDescription>
          )}
          {working && !problem && (
            <p className="text-sm text-pretty">
              O agente ainda está trabalhando. O que ele fizer agora só vai se for enviado a este branch.
            </p>
          )}
          {unsent && (
            <Field orientation="horizontal" className="mt-1">
              <Checkbox
                id={`${id}-leave`}
                checked={leaves}
                onCheckedChange={(on) => setAccepted(on ? unsent : "")}
                aria-describedby={`${id}-unsent`}
              />
              <FieldContent>
                <FieldLabel htmlFor={`${id}-leave`}>Passar assim mesmo</FieldLabel>
                <p id={`${id}-unsent`} className="text-sm text-pretty">
                  {unsent}
                </p>
              </FieldContent>
            </Field>
          )}
        </section>
        <section aria-labelledby={`${id}-title`} className="flex min-w-0 flex-col gap-1.5">
          <h3 id={`${id}-title`} className="text-sm font-medium">
            Título
          </h3>
          <p className="text-sm wrap-anywhere">{sandbox.title || repoName(sandbox.repoUrl ?? "")}</p>
          <FieldDescription>
            Também vai, e dá nome à sandbox da pessoa. Para mudar, renomeie a sua sandbox antes.
          </FieldDescription>
        </section>
        <Field>
          <FieldLabel htmlFor={`${id}-summary`}>Resumo</FieldLabel>
          <Textarea
            id={`${id}-summary`}
            rows={8}
            maxLength={MAX_SUMMARY}
            className="max-h-64"
            aria-describedby={`${id}-summary-help`}
            value={summary}
            onChange={(e) => setSummary(e.target.value)}
          />
          <FieldDescription id={`${id}-summary-help`}>
            Revise antes de enviar: a pessoa lê tudo, e pode passar o texto ao agente dela. Não inclua senhas nem
            chaves.
          </FieldDescription>
        </Field>
        {offer.isError && <FieldError className="first-letter:uppercase">{offer.error.message}.</FieldError>}
      </FieldGroup>
      <DialogFooter>
        <DialogClose render={<Button type="button" variant="outline" className="pointer-coarse:h-11" />}>
          Cancelar
        </DialogClose>
        <Button type="submit" className="pointer-coarse:h-11" disabled={!ready || checking || offer.isPending}>
          {offer.isPending && <Spinner data-icon="inline-start" />}
          Oferecer
        </Button>
      </DialogFooter>
    </form>
  )
}
