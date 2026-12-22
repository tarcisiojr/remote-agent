import { useId, useState } from "react"
import { useMutation, useQueries, useQueryClient } from "@tanstack/react-query"
import { EyeIcon, UserRoundPlusIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Spinner } from "@/components/ui/spinner"
import { useMe } from "@/features/auth/auth-gate"
import { usePanel, type PanelProps } from "@/features/header/use-panel"
import { api, type SessionShare, type ShareLevel, type SharingPolicy, type ShareRequest } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { changeLevel, shareTimes, untilText, watchingText } from "@/lib/sharing"
import { toastError } from "@/lib/toast-error"
import { useArrivals, useSessionShares, useStopSharing } from "./use-sharing"

interface Shared {
  sandboxId: string
  session: string
  /** Os times de que a sandbox é ou veio: o que é deles fica neles. */
  teamIds: string[]
  now: Date
}

/** Convida alguém para ver a sessão, mostra quem está vendo e encerra o acesso. */
export function SharePopover({ ref, menu, ...shared }: PanelProps & Shared) {
  const { sandboxId, session } = shared
  const [open, setOpen] = usePanel(ref)
  const { data } = useSessionShares(sandboxId, session)
  const shares = data?.shares ?? []
  const watching = shares.filter((s) => s.watching)
  useArrivals(data?.shares)
  const presence = watchingText(watching.map((s) => s.name))
  return (
    <Popover open={open} onOpenChange={setOpen}>
      {!menu && (
        <PopoverTrigger
          render={
            <Button
              variant="ghost"
              size="sm"
              title={presence || "Compartilhar"}
              aria-label={presence ? `Compartilhar: ${presence}` : "Compartilhar"}
              className="relative pointer-coarse:h-11 pointer-coarse:min-w-11"
            >
              {watching.length > 0 ? (
                <EyeIcon data-icon="inline-start" />
              ) : (
                <UserRoundPlusIcon data-icon="inline-start" />
              )}
              {watching.length > 0 && (
                <Badge
                  aria-hidden
                  className="absolute bottom-1/2 left-1/2 mb-0.5 ml-0.5 h-4 min-w-4 px-1 text-[0.6875rem] tabular-nums @min-[72rem]/header:static @min-[72rem]/header:m-0"
                >
                  {watching.length}
                </Badge>
              )}
              <span aria-hidden className="hidden @min-[72rem]/header:inline">
                {watching.length > 0 ? "acompanhando" : "Compartilhar"}
              </span>
            </Button>
          }
        />
      )}
      <PopoverContent
        aria-label="Compartilhar sessão"
        anchor={menu}
        finalFocus={menu}
        align="end"
        className="max-h-(--available-height) w-96 max-w-[calc(100vw-1rem)] gap-4 overflow-y-auto"
      >
        {data ? (
          <>
            {data.policy.watch.value ? (
              <InviteForm {...shared} policy={data.policy} />
            ) : (
              <p className="text-sm text-muted-foreground">
                {data.policy.watch.origin === "team" ? "O time" : "A organização"} não deixa compartilhar sessões.
              </p>
            )}
            {shares.length > 0 && <ShareList {...shared} shares={shares} policy={data.policy} />}
          </>
        ) : (
          <p role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
            <Spinner /> Carregando…
          </p>
        )}
      </PopoverContent>
    </Popover>
  )
}

const BY_EMAIL = "email"
const LEVELS: { value: ShareLevel; label: string }[] = [
  { value: "watch", label: "Só ver" },
  { value: "suggest", label: "Ver e sugerir" },
]
const LEVEL_HELP: Record<ShareLevel, string> = {
  watch: "Vê a tela ao vivo e não digita.",
  suggest: "Vê a tela e escreve sugestões. Nada chega ao agente sem você aceitar.",
}

function InviteForm({ sandboxId, session, teamIds, policy }: Shared & { policy: SharingPolicy }) {
  const id = useId()
  const me = useMe()
  const queryClient = useQueryClient()
  const teams = me.teams.filter((t) => teamIds.length === 0 || teamIds.includes(t.id))
  const members = useQueries({
    queries: teams.map((t) => ({ queryKey: queryKeys.teamMembers(t.id), queryFn: () => api.listTeamMembers(t.id) })),
  })
  const colleagues = [
    ...new Map(
      members.flatMap(({ data }) => data ?? []).flatMap((m) => (m.userId === me.id ? [] : [[m.userId, m] as const]))
    ).values(),
  ].sort((a, b) => a.name.localeCompare(b.name))
  const who = [
    ...colleagues.map((m) => ({ value: `person:${m.email}`, label: m.name })),
    ...teams
      .filter((_, i) => (members[i].data?.length ?? 0) > 1)
      .map((t) => ({ value: `team:${t.id}`, label: `Todos do time ${t.name}` })),
    ...(policy.outsideTeam.value ? [{ value: BY_EMAIL, label: "Outra pessoa, pelo e-mail" }] : []),
  ]
  const [chosen, setChosen] = useState("")
  const [email, setEmail] = useState("")
  const [wanted, setLevel] = useState<ShareLevel>("watch")
  const level = policy.suggest.value ? wanted : "watch"
  const times = shareTimes(policy.maxSeconds.value)
  const [seconds, setSeconds] = useState(times.proposed)
  // Uma pessoa só para escolher já vem escolhida.
  const target = chosen || (who.length === 1 ? who[0].value : "")

  const invite = useMutation({
    mutationFn: (req: ShareRequest) => api.shareSession(sandboxId, session, req),
    onSuccess: (made) => {
      setChosen("")
      setEmail("")
      toast.success(
        made.length === 1 ? `${made[0].name} já pode acompanhar` : `${made.length} pessoas já podem acompanhar`
      )
    },
    onError: toastError("Não foi possível compartilhar"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.sessionShares(sandboxId, session) }),
  })
  const request = (): ShareRequest | null => {
    const until = Math.min(seconds, policy.maxSeconds.value)
    if (target === BY_EMAIL) return email.trim() ? { email: email.trim(), seconds: until, level } : null
    if (target.startsWith("team:")) return { teamId: target.slice(5), seconds: until, level }
    return target ? { email: target.slice(7), seconds: until, level } : null
  }

  if (members.some((m) => m.isPending)) {
    return (
      <p role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
        <Spinner /> Carregando…
      </p>
    )
  }
  if (who.length === 0) {
    return (
      <p className="text-sm text-pretty text-muted-foreground">
        {members.some((m) => m.isError)
          ? "Não foi possível carregar as pessoas do time. Feche e tente de novo."
          : "Só quem divide um time com você pode acompanhar esta sessão, e não há ninguém para convidar."}
      </p>
    )
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        const req = request()
        if (req && !invite.isPending) invite.mutate(req)
      }}
    >
      <FieldGroup className="gap-4">
        <Field>
          <FieldLabel htmlFor={`${id}-who`}>Quem pode acompanhar</FieldLabel>
          <OptionSelect
            id={`${id}-who`}
            options={who}
            value={target}
            placeholder="Escolha uma pessoa ou um time"
            onChange={setChosen}
          />
          {target.startsWith("team:") && (
            <FieldDescription>Quem administra a plataforma fica de fora: convide pelo nome.</FieldDescription>
          )}
        </Field>
        {target === BY_EMAIL && (
          <Field>
            <FieldLabel htmlFor={`${id}-email`}>E-mail</FieldLabel>
            <Input
              id={`${id}-email`}
              type="email"
              autoComplete="off"
              className="pointer-coarse:h-11"
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
          </Field>
        )}
        {policy.suggest.value && (
          <Field>
            <FieldLabel htmlFor={`${id}-level`}>O que a pessoa pode fazer</FieldLabel>
            <OptionSelect
              id={`${id}-level`}
              describedBy={`${id}-level-help`}
              options={LEVELS}
              value={level}
              onChange={(v) => setLevel(v as ShareLevel)}
            />
            <FieldDescription id={`${id}-level-help`}>{LEVEL_HELP[level]}</FieldDescription>
          </Field>
        )}
        <Field>
          <FieldLabel htmlFor={`${id}-time`}>Por quanto tempo</FieldLabel>
          <OptionSelect
            id={`${id}-time`}
            options={times.options}
            value={String(Math.min(seconds, policy.maxSeconds.value))}
            onChange={(v) => setSeconds(Number(v))}
          />
          <FieldDescription>
            {!policy.suggest.value && `${LEVEL_HELP.watch} `}
            Senhas, códigos de login e chaves que aparecerem na tela também são vistos.
          </FieldDescription>
        </Field>
        <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!request() || invite.isPending}>
          {invite.isPending && <Spinner data-icon="inline-start" />}
          Compartilhar
        </Button>
      </FieldGroup>
    </form>
  )
}

function ShareList({
  sandboxId,
  session,
  now,
  shares,
  policy,
}: Shared & { shares: SessionShare[]; policy: SharingPolicy }) {
  const id = useId()
  const stop = useStopSharing(sandboxId, session)
  const queryClient = useQueryClient()
  const change = useMutation({
    mutationFn: (share: SessionShare) => api.shareSession(sandboxId, session, changeLevel(share, now)),
    onSuccess: (_, { name, level }) =>
      toast.success(level === "suggest" ? `${name} agora só vê a sessão` : `${name} agora pode sugerir`),
    onError: toastError("Não foi possível mudar o convite"),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.sessionShares(sandboxId, session) }),
  })
  const canSuggest = (s: SessionShare) => policy.suggest.value && s.level === "suggest"
  return (
    <section aria-labelledby={id} className="border-t border-border pt-3">
      <div className="flex min-h-8 items-center justify-between gap-2">
        <h3 id={id} className="text-xs font-medium text-muted-foreground">
          Com acesso agora
        </h3>
        {shares.length > 1 && (
          <Button
            variant="ghost"
            size="xs"
            className="-mr-2 pointer-coarse:h-11"
            disabled={stop.isPending}
            onClick={() => stop.mutate(undefined)}
          >
            Parar com todos
          </Button>
        )}
      </div>
      <ul>
        {shares.map((s) => (
          <li key={s.id} className="flex items-center gap-2 py-1">
            <div className="min-w-0 flex-1">
              <p className="truncate text-sm" title={s.email}>
                {s.name}
              </p>
              <p className="flex items-center gap-1 text-xs text-muted-foreground">
                {s.watching && <EyeIcon aria-hidden className="size-3.5 shrink-0" />}
                {s.watching ? "Acompanhando, até" : "Até"} {untilText(s.expiresAt, now)}
              </p>
              {canSuggest(s) && <p className="text-xs text-muted-foreground">Pode sugerir</p>}
            </div>
            {policy.watch.value && policy.suggest.value && (
              <Button
                variant="ghost"
                size="sm"
                className="pointer-coarse:h-11"
                aria-label={canSuggest(s) ? `Deixar ${s.name} só ver` : `Deixar ${s.name} sugerir`}
                disabled={change.isPending}
                onClick={() => change.mutate(s)}
              >
                {canSuggest(s) ? "Deixar só ver" : "Deixar sugerir"}
              </Button>
            )}
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              aria-label={`Parar de compartilhar com ${s.name}`}
              disabled={stop.isPending}
              onClick={() => stop.mutate(s)}
            >
              Parar
            </Button>
          </li>
        ))}
      </ul>
    </section>
  )
}
