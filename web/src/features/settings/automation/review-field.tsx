import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CircleAlertIcon, CircleCheckIcon, CircleDashedIcon, ScanSearchIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type CodeReview, type Trigger } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { toastError } from "@/lib/toast-error"
import { DEFAULT_MENTION } from "../listen"
import { LoadError } from "../load-error"
import { REVIEW_OPTIONS, REVIEW_STATES, reviewChoice, reviewOf, reviewSummary, type ReviewChoice } from "./review"
import { triggerTitle } from "./trigger-title"

/** Liga o revisor: um agente que lê os MRs e PRs e comenta, sem publicar código. */
export function ReviewField({
  id,
  className,
  mention,
  value,
  onChange,
}: {
  id: string
  className?: string
  mention?: string
  value: ReviewChoice
  onChange: (value: ReviewChoice) => void
}) {
  return (
    <Field className={className}>
      <FieldLabel htmlFor={id}>Revisar MRs e PRs</FieldLabel>
      <OptionSelect id={id} options={REVIEW_OPTIONS} value={value} onChange={(v) => onChange(v as ReviewChoice)} />
      <FieldDescription>{REVIEW_OPTIONS.find((o) => o.value === value)?.help}</FieldDescription>
      {value !== "off" && (
        <FieldDescription>
          Ele comenta e nunca aprova, mescla nem publica código. Para pedir, comente{" "}
          <code className="font-mono">{mention?.trim() || DEFAULT_MENTION} revisar</code>. Num fork, só a pedido de quem
          administra o repositório. Cada revisão usa uma vaga de sandbox do dono e só começa se sobrar outra livre. Num
          gatilho de time, valem também o limite e o orçamento do time.
        </FieldDescription>
      )}
    </Field>
  )
}

/** Mostra se o gatilho revisa e as últimas revisões, e deixa quem edita mudar. */
export function ReviewEditor({ trigger }: { trigger: Trigger }) {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [choice, setChoice] = useState<ReviewChoice>("off")
  const editable = allows(trigger, "trigger:edit")
  const save = useMutation({
    mutationFn: () => {
      const review = reviewOf(choice)
      return api.updateTrigger(trigger.id, review ? { review } : { reviewOff: true })
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.triggers })
      setOpen(false)
    },
    onError: toastError("Não foi possível mudar o revisor"),
  })
  if (!editable && !trigger.review) {
    return <p className="truncate text-xs text-muted-foreground">{reviewSummary(trigger.review)}</p>
  }
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (next) setChoice(reviewChoice(trigger.review))
        setOpen(next)
      }}
    >
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="-ml-2 flex max-w-full justify-start px-2 font-sans font-normal text-muted-foreground pointer-coarse:h-11"
            aria-label={`${reviewSummary(trigger.review)}: revisor de ${triggerTitle(trigger)}`}
          >
            <ScanSearchIcon data-icon="inline-start" />
            <span className="truncate">{reviewSummary(trigger.review)}</span>
          </Button>
        }
      />
      <PopoverContent
        aria-label="Revisor de código"
        align="start"
        className="flex max-h-[min(36rem,var(--available-height))] w-[28rem] max-w-[calc(100vw-2rem)] flex-col gap-4 overflow-y-auto"
      >
        {editable && (
          <form
            className="flex flex-col gap-4"
            onSubmit={(e) => {
              e.preventDefault()
              save.mutate()
            }}
          >
            <ReviewField id={`review-${trigger.id}`} mention={trigger.mention} value={choice} onChange={setChoice} />
            <Button type="submit" size="sm" className="self-start pointer-coarse:h-11" disabled={save.isPending}>
              Salvar
            </Button>
          </form>
        )}
        <LatestReviews triggerId={trigger.id} />
      </PopoverContent>
    </Popover>
  )
}

function LatestReviews({ triggerId }: { triggerId: string }) {
  const list = useQuery({
    queryKey: queryKeys.triggerReviews(triggerId),
    queryFn: () => api.listReviews(triggerId),
    refetchInterval: 5000,
  })
  const now = new Date()
  return (
    <section className="flex flex-col gap-2" aria-label="Últimas revisões">
      <h4 className="text-xs font-medium text-muted-foreground">Últimas revisões</h4>
      {list.isPending && <Skeleton className="h-8 w-full" />}
      {list.isError && <LoadError what="as revisões" error={list.error} onRetry={() => void list.refetch()} />}
      {list.data?.length === 0 && <p className="text-sm text-muted-foreground">Nenhuma revisão ainda.</p>}
      {!!list.data?.length && (
        <ul className="flex flex-col divide-y">
          {list.data.map((r) => (
            <ReviewRow key={r.id} review={r} now={now} />
          ))}
        </ul>
      )}
    </section>
  )
}

function ReviewRow({ review: r, now }: { review: CodeReview; now: Date }) {
  const Icon = r.state === "failed" ? CircleAlertIcon : r.state === "done" ? CircleCheckIcon : CircleDashedIcon
  const comments = r.comments === 1 ? "1 comentário" : `${r.comments} comentários`
  const title = r.title || `MR ou PR ${r.number}`
  return (
    <li className="flex flex-col gap-0.5 py-2 text-sm">
      {/^https?:\/\//.test(r.url) ? (
        <a
          href={r.url}
          target="_blank"
          rel="noreferrer"
          className="flex min-w-0 items-center hover:underline pointer-coarse:min-h-11"
        >
          <span className="truncate">{title}</span>
        </a>
      ) : (
        <span className="truncate">{title}</span>
      )}
      <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
        <Icon aria-hidden className={r.state === "failed" ? "size-3.5 text-destructive" : "size-3.5"} />
        <span>
          {REVIEW_STATES[r.state]}
          {r.state === "done" && `, ${comments}`} ·{" "}
          {r.commit && (
            <>
              <span className="font-mono">{r.commit.slice(0, 8)}</span> ·{" "}
            </>
          )}
          {formatRelative(new Date(r.updatedAt), now)}
        </span>
      </p>
      {r.detail && (
        <p className="text-xs break-words text-muted-foreground">
          {r.detail.charAt(0).toUpperCase() + r.detail.slice(1)}
        </p>
      )}
    </li>
  )
}
