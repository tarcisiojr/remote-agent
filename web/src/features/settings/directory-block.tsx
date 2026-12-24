import { useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ChevronRightIcon, KeyRoundIcon, PencilIcon, PlusIcon, TriangleAlertIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { api, SSO_PROVIDER, type Access, type Directory, type DirectoryProblem, type DirectoryToken } from "@/lib/api"
import { lastUse, tokenExpiry } from "@/lib/api-tokens"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { CopyRow } from "./copy-row"
import { LoadError } from "./load-error"
import { TextField } from "./login-providers-block"
import { SettingsGroupBlock } from "./settings-section"

const WHEN = new Intl.DateTimeFormat("pt-BR", { dateStyle: "short", timeStyle: "short" })
const MAX_TOKENS = 2

/** O provedor de login avisa, por SCIM, quem entrou, mudou ou saiu. */
export function DirectoryBlock({ access }: { access: Access }) {
  const sources = [...(access.sso ? [{ id: SSO_PROVIDER, name: "SSO da instalação" }] : []), ...access.providers]
  return (
    <SettingsGroupBlock title="Contas pelo provedor (SCIM)">
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        O provedor avisa quando alguém sai da empresa, e a pessoa perde o acesso na hora. As sandboxes dela ficam. Ele
        também manda grupos, que você liga a times em Grupos e times.
      </p>
      {sources.length === 0 ? (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Adicione um provedor de login em Provedores para ligá-lo aqui.
        </p>
      ) : (
        <ul className="flex flex-col divide-y divide-border border-y border-border">
          {sources.map((s) => (
            <li key={s.id} className="py-2.5">
              <Source id={s.id} name={s.name} />
            </li>
          ))}
        </ul>
      )}
    </SettingsGroupBlock>
  )
}

function Source({ id, name }: { id: string; name: string }) {
  const [editing, setEditing] = useState(false)
  // Aqui, e não em Tokens: editar antes de copiar não pode perder o que só aparece uma vez.
  const [created, setCreated] = useState<CreatedToken>()
  const directory = useQuery({ queryKey: queryKeys.directory(id), queryFn: () => api.getDirectory(id) })
  if (directory.isError) {
    return <LoadError what={`o SCIM de ${name}`} error={directory.error} onRetry={() => void directory.refetch()} />
  }
  if (!directory.data) {
    return <Skeleton className="h-10 w-full" />
  }
  const d = directory.data
  if (editing) {
    return <DirectoryForm name={name} saved={d} onClose={() => setEditing(false)} />
  }
  return (
    <div className="flex flex-col gap-3">
      <div className="flex items-center gap-3">
        <div className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-sm font-medium">{name}</span>
          <span className="text-xs text-pretty text-muted-foreground">{summary(d)}</span>
          {d.enabled && d.stopped && <Warning>{STOPPED[d.stopped]}</Warning>}
          {d.enabled && !d.stopped && <TokenWarning tokens={d.tokens} />}
          {d.enabled && d.problem && (
            <Warning>
              Último problema{d.problemAt && `, em ${WHEN.format(new Date(d.problemAt))}`}: {d.problem}.
            </Warning>
          )}
        </div>
        <Button
          variant="ghost"
          size="icon-sm"
          className="pointer-coarse:size-11"
          aria-label={`Editar o SCIM de ${name}`}
          title="Editar"
          onClick={() => setEditing(true)}
        >
          <PencilIcon />
        </Button>
      </div>
      <Tokens name={name} directory={d} created={created} onCreated={setCreated} />
      {d.enabled && !d.stopped && <Attention directory={d} />}
    </div>
  )
}

function summary(d: Directory): string {
  if (!d.enabled) return "Desligado"
  if (!d.lastChangeAt) return "Ligado. O provedor ainda não mandou ninguém."
  const people = d.total === 1 ? "1 pessoa" : `${d.total} pessoas`
  const off = d.off === 1 ? "1 desligada" : `${d.off} desligadas`
  return `${people}, ${off} · último aviso em ${WHEN.format(new Date(d.lastChangeAt))}`
}

/** Por que o SCIM não vale, e o que fazer. */
const STOPPED = {
  absent: "A instalação não tem mais este login, e o provedor não pode mais mandar ninguém.",
  moved:
    "O endereço do provedor mudou, e o SCIM parou: as pessoas podem ser de outra organização. Editar e salvar apaga as pessoas, os grupos e os tokens do anterior.",
}

function Warning({ children }: { children: ReactNode }) {
  return (
    <span className="mt-1 flex max-w-[65ch] items-start gap-1.5 text-xs wrap-anywhere">
      <TriangleAlertIcon aria-hidden className="mt-px size-3.5 shrink-0 text-warning" />
      <span>{children}</span>
    </span>
  )
}

/** Sem um token que valha, o provedor não chama, e a plataforma não fica sabendo quem saiu. */
function TokenWarning({ tokens }: { tokens: DirectoryToken[] }) {
  if (tokens.length === 0) {
    return <Warning>Nenhum token vale: o provedor não consegue avisar quem saiu. Crie um e cole-o nele.</Warning>
  }
  const ends = tokens.map((t) => t.expiresAt ?? "").sort()
  const last = tokenExpiry({ expiresAt: ends.at(-1)!, expired: false })
  if (ends[0] === "" || last.state === "valid") return null
  return (
    <Warning>
      O último token {last.text}. Depois disso, o provedor não consegue avisar quem saiu: crie outro e cole-o nele.
    </Warning>
  )
}

type CreatedToken = Awaited<ReturnType<typeof api.createDirectoryToken>>

const VALIDITIES = [
  { value: "0", label: "Sem prazo" },
  { value: "90", label: "90 dias" },
  { value: "180", label: "180 dias" },
  { value: "365", label: "1 ano" },
]

function Tokens({
  name,
  directory,
  created,
  onCreated,
}: {
  name: string
  directory: Directory
  created?: CreatedToken
  onCreated: (token?: CreatedToken) => void
}) {
  const queryClient = useQueryClient()
  const { provider, tokens } = directory
  const receiving = directory.enabled && !directory.stopped
  const [days, setDays] = useState("0")
  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.directory(provider) })
  const create = useMutation({
    mutationFn: () => api.createDirectoryToken(provider, Number(days)),
    onSuccess: onCreated,
    onError: toastError("Não foi possível criar o token"),
    onSettled: refresh,
  })
  const revoke = useMutation({
    mutationFn: (id: string) => api.revokeDirectoryToken(provider, id),
    onSuccess: (_, id) => {
      toast.success("Token revogado")
      if (id === created?.id) onCreated(undefined)
    },
    onError: toastError("Não foi possível revogar o token"),
    onSettled: refresh,
  })
  if (!receiving && tokens.length === 0) return null
  return (
    <div role="group" aria-label={`Conexão de ${name}`} className="flex max-w-2xl flex-col gap-2">
      {receiving ? (
        <CopyRow label="Endereço" value={directory.url} />
      ) : (
        <p className="text-xs text-pretty text-muted-foreground">
          {tokens.length === 1 ? "Este token não recebe" : "Estes tokens não recebem"} ninguém enquanto o SCIM não vale.
          Revogue o que o provedor não vai mais usar.
        </p>
      )}
      {tokens.map((t) => (
        <TokenRow key={t.id} token={t} busy={revoke.isPending} onRevoke={() => revoke.mutate(t.id)} />
      ))}
      {receiving && created && (
        <Alert ref={focusOnce} tabIndex={-1} className="outline-none">
          <KeyRoundIcon />
          <AlertTitle>Token criado</AlertTitle>
          <AlertDescription className="flex min-w-0 flex-col gap-3">
            <p>
              Cole-o agora no provedor. Ele não aparece de novo.
              {tokens.length > 1 && " O anterior ainda vale por até 7 dias, para dar tempo da troca."}
            </p>
            <CopyRow label="Token" value={created.secret} />
            <Button
              variant="outline"
              size="sm"
              className="self-start pointer-coarse:h-11"
              onClick={() => onCreated(undefined)}
            >
              Já copiei
            </Button>
          </AlertDescription>
        </Alert>
      )}
      {!receiving ? null : tokens.length < MAX_TOKENS ? (
        <div className="flex flex-wrap items-center gap-2">
          <div className="w-32">
            <OptionSelect
              id={`scim-${provider}-days`}
              label={`Validade do token novo de ${name}`}
              options={VALIDITIES}
              value={days}
              onChange={setDays}
            />
          </div>
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={create.isPending}
            onClick={() => create.mutate()}
          >
            {create.isPending ? <Spinner data-icon="inline-start" /> : <PlusIcon data-icon="inline-start" />}
            {tokens.length === 0 ? "Criar token" : "Criar outro token"}
          </Button>
        </div>
      ) : (
        <p className="text-xs text-muted-foreground">
          Dois tokens valem ao mesmo tempo. Para criar outro, revogue o que o provedor não usa mais.
        </p>
      )}
    </div>
  )
}

function focusOnce(element: HTMLElement | null) {
  element?.focus()
}

function TokenRow({ token, busy, onRevoke }: { token: DirectoryToken; busy: boolean; onRevoke: () => void }) {
  const until = token.expiresAt ? tokenExpiry({ expiresAt: token.expiresAt, expired: false }).text : "sem prazo"
  return (
    <div className="flex min-w-0 items-center gap-2">
      <span className="w-24 shrink-0 text-xs text-muted-foreground">Token</span>
      <span className="min-w-0 flex-1 text-xs">
        <span className="font-mono">rsc_…{token.hint}</span>
        <span className="text-muted-foreground">
          {" "}
          · {lastUse(token)}, {until}
        </span>
      </span>
      <ConfirmDeleteButton
        label={`Revogar o token do SCIM que termina em ${token.hint}`}
        title={`Revogar o token que termina em ${token.hint}?`}
        description="O provedor para de avisar quem entrou e saiu até receber outro token. Quem já está bloqueada continua."
        confirmLabel="Revogar"
        disabled={busy}
        onConfirm={onRevoke}
      />
    </div>
  )
}

/** O que cada situação quer dizer, da mais urgente para a menos. */
const PROBLEMS: { id: DirectoryProblem; title: string; about: string }[] = [
  {
    id: "other_account",
    title: "Outra conta ainda ativa",
    about:
      "O provedor desligou alguém com este e-mail, e esta conta entra de outro jeito. Se for a mesma pessoa, bloqueie-a em Pessoas.",
  },
  {
    id: "lost",
    title: "Desligada no provedor, conta não achada",
    about:
      "O provedor desligou, mas a plataforma não sabe qual é a conta, e nenhuma foi bloqueada. Se a pessoa tem uma, bloqueie-a em Pessoas. Se ela ainda não tem, nada a fazer: o login dela será recusado.",
  },
  {
    id: "conflict",
    title: "Mais de uma conta",
    about:
      "Mais de uma conta tem este identificador, e o provedor não alcança todas. Confira o campo do token de login: ele precisa ser único por pessoa.",
  },
  {
    id: "restored",
    title: "Veio de um backup",
    about: "Fica bloqueada até o provedor mandá-la de novo ou ela entrar por ele.",
  },
  {
    id: "unmanaged",
    title: "O provedor não a mandou",
    about:
      "Entra por este provedor, mas ele não vai desligá-la. Inclua-a nele, ou bloqueie-a em Pessoas quando ela sair.",
  },
  {
    id: "waiting",
    title: "Ainda não entrou",
    about:
      "A conta nasce no primeiro login. Se a pessoa já usa a plataforma, o campo do token de login não traz o mesmo valor do externalId.",
  },
]

function Attention({ directory: { attention, pending } }: { directory: Directory }) {
  const open = PROBLEMS.filter((p) => pending[p.id])
  if (open.length === 0) return null
  return (
    <div className="flex max-w-2xl flex-col">
      {open.map((p) => {
        const people = attention.filter((a) => a.problem === p.id)
        const rest = pending[p.id]! - people.length
        return (
          <details key={p.id} className="group">
            <summary className="flex min-h-8 cursor-pointer list-none items-center gap-2 rounded-sm text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11 [&::-webkit-details-marker]:hidden">
              <ChevronRightIcon aria-hidden className="size-4 shrink-0 text-muted-foreground group-open:rotate-90" />
              {p.title}
              <span className="text-xs text-muted-foreground tabular-nums">{pending[p.id]}</span>
            </summary>
            <div className="flex flex-col gap-1.5 pt-1 pb-3 pl-6 text-xs">
              <p className="max-w-[65ch] text-pretty text-muted-foreground">{p.about}</p>
              <ul className="flex flex-col gap-1">
                {people.map((a, i) => (
                  <li key={i} className="wrap-anywhere">
                    {a.name}
                    {a.email !== a.name && <span className="text-muted-foreground"> · {a.email}</span>}
                    {p.id === "lost" && a.userId && " · há uma conta ativa com este e-mail"}
                  </li>
                ))}
              </ul>
              {rest > 0 && <p className="text-muted-foreground">E mais {rest}.</p>}
            </div>
          </details>
        )
      })}
    </div>
  )
}

function DirectoryForm({ name, saved, onClose }: { name: string; saved: Directory; onClose: () => void }) {
  const queryClient = useQueryClient()
  const id = `scim-${saved.provider}`
  const [enabled, setEnabled] = useState(saved.enabled)
  const [claim, setClaim] = useState(saved.claim)
  const [brake, setBrake] = useState(String(saved.maxBlocksPerHour))
  const [leaves, setLeaves] = useState(String(saved.maxLeavesPerHour))
  const save = useMutation({
    mutationFn: () =>
      api.setDirectory(saved.provider, {
        enabled,
        claim: claim.trim(),
        maxBlocksPerHour: Number(brake),
        maxLeavesPerHour: Number(leaves),
      }),
    onSuccess: async () => {
      toast.success(`SCIM de ${name} salvo`)
      onClose()
      await queryClient.invalidateQueries({ queryKey: queryKeys.access })
    },
    onError: toastError("Não foi possível salvar o SCIM"),
  })
  const ready = claim.trim() !== "" && [brake, leaves].every((n) => /^\d{1,5}$/.test(n))
  return (
    <form
      className="max-w-2xl py-1"
      aria-label={`SCIM de ${name}`}
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) save.mutate()
      }}
    >
      <FieldGroup>
        <h4 className="text-sm font-medium">{name}</h4>
        {saved.stopped && <Warning>{STOPPED[saved.stopped]}</Warning>}
        <Field orientation="horizontal">
          <FieldContent>
            <FieldLabel htmlFor={`${id}-on`}>Receber as contas deste provedor</FieldLabel>
            <FieldDescription>
              Só ele reativa quem ele desligar. Contas com senha ou de outro provedor não mudam, mesmo com o mesmo
              e-mail.
            </FieldDescription>
          </FieldContent>
          <Switch ref={focusOnce} id={`${id}-on`} checked={enabled} onCheckedChange={setEnabled} />
        </Field>
        <TextField
          id={`${id}-claim`}
          label="Campo do token de login"
          mono
          value={claim}
          onChange={setClaim}
          help="Precisa trazer, no ID token, o mesmo valor que o provedor manda como externalId. Use um identificador fixo, como sub; e-mail e nome não servem."
        />
        <TextField
          id={`${id}-brake`}
          label="Desligamentos por hora"
          type="number"
          value={brake}
          onChange={setBrake}
          help="Um erro no provedor não tira todo mundo de uma vez: acima disso ele recebe um erro, e você, um aviso. Zero não limita."
        />
        <TextField
          id={`${id}-leaves`}
          label="Saídas de time por hora"
          type="number"
          value={leaves}
          onChange={setLeaves}
          help="Quantas pessoas os grupos deste provedor podem tirar de times. Um aviso que passa disso é recusado inteiro, e ninguém sai. Zero não limita."
        />
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready || save.isPending}>
            {save.isPending && <Spinner data-icon="inline-start" />}
            Salvar
          </Button>
          <Button type="button" size="sm" variant="ghost" className="pointer-coarse:h-11" onClick={onClose}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}
