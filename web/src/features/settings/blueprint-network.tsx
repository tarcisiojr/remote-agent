import { useEffect, useId, useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  CircleAlertIcon,
  CircleCheckIcon,
  CircleDashedIcon,
  ClockIcon,
  TriangleAlertIcon,
  UsersIcon,
  XIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, ApiError, type BlueprintNetwork as Network } from "@/lib/api"
import { day } from "@/lib/image-check"
import { MAX_LISTED_HOSTS, reaches, typedHost } from "@/lib/network-hosts"
import { queryKeys } from "@/lib/query-keys"
import { ConfirmDialog } from "./confirm-delete-button"
import { LoadError } from "./load-error"
import { RequestHost } from "@/features/network/request-host"
import { SettingsGroupBlock } from "./settings-section"

/** O que a pessoa mudou e ainda não salvou, com a revisão que ela viu. */
interface Draft {
  restricted: boolean
  hosts: string[]
  revision: number
}

/** Destinos da internet de um blueprint: os da organização, ou só alguns deles. */
export function BlueprintNetwork({
  id,
  name,
  onDirty,
}: {
  id: string
  name: string
  onDirty: (dirty: boolean) => void
}) {
  const network = useQuery({ queryKey: queryKeys.blueprintNetwork(id), queryFn: () => api.getBlueprintNetwork(id) })
  return (
    <SettingsGroupBlock title="Rede">
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Vale para todas as sandboxes deste blueprint, inclusive as abertas, em até 20 segundos. A API do agente e o git
        da plataforma continuam funcionando.
      </p>
      {network.isPending && <Skeleton className="h-20 w-full max-w-xl" />}
      {network.isError && !network.data && (
        <LoadError what="a rede do blueprint" error={network.error} onRetry={() => void network.refetch()} />
      )}
      {network.data &&
        (network.data.editable ? (
          <NetworkForm id={id} blueprint={name} network={network.data} onDirty={onDirty} />
        ) : (
          <NetworkSummary network={network.data} />
        ))}
    </SettingsGroupBlock>
  )
}

function NetworkSummary({ network }: { network: Network }) {
  if (!network.restricted) {
    return (
      <>
        <p className="text-sm">Usa os destinos da organização.</p>
        <GrantedHosts network={network} hosts={[]} />
      </>
    )
  }
  return (
    <>
      <p className="text-sm">Só estes destinos:</p>
      <HostList network={network} hosts={network.hosts.map((h) => h.host)} />
      <GrantedHosts network={network} hosts={network.hosts.map((h) => h.host)} />
    </>
  )
}

function NetworkForm({
  id,
  blueprint,
  network,
  onDirty,
}: {
  id: string
  blueprint: string
  network: Network
  onDirty: (dirty: boolean) => void
}) {
  const queryClient = useQueryClient()
  const name = useId()
  const [draft, setDraft] = useState<Draft>()
  const [confirming, setConfirming] = useState(false)
  const saved: Draft = {
    restricted: network.restricted,
    hosts: network.hosts.map((h) => h.host),
    revision: network.revision,
  }
  const now = draft ?? saved
  const dirty =
    now.restricted !== saved.restricted ||
    (now.restricted && [...now.hosts].sort().join() !== [...saved.hosts].sort().join())
  const outdated = dirty && now.revision !== saved.revision
  useEffect(() => onDirty(dirty), [dirty, onDirty])
  useEffect(() => () => onDirty(false), [onDirty])

  const change = (next: Partial<Draft>) => setDraft({ ...now, ...next })
  const key = queryKeys.blueprintNetwork(id)
  const save = useMutation({
    mutationFn: async () => {
      if (now.restricted) return api.setBlueprintNetwork(id, { hosts: now.hosts, revision: now.revision })
      await api.clearBlueprintNetwork(id, now.revision)
      return undefined
    },
    onSuccess: async (view) => {
      if (view) queryClient.setQueryData(key, view)
      else await queryClient.invalidateQueries({ queryKey: key })
      setDraft(undefined)
      toast.success("Rede do blueprint salva", {
        description: "Vale também para as sandboxes abertas, em até 20 segundos.",
      })
    },
    // Com a lista atual em mãos, a tela mostra que ela mudou.
    onError: (err) => {
      if (err instanceof ApiError && err.code === "network_list_changed") {
        void queryClient.invalidateQueries({ queryKey: key })
      }
    },
  })
  const failure = save.error && !(save.error instanceof ApiError && save.error.code === "network_list_changed")

  return (
    <form
      className="flex max-w-xl flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault()
        if (saved.restricted && !now.restricted) setConfirming(true)
        else save.mutate()
      }}
    >
      <fieldset disabled={save.isPending} className="flex flex-col">
        <legend className="sr-only">Destinos que as sandboxes alcançam</legend>
        {[
          { restricted: false, label: "Os destinos da organização" },
          { restricted: true, label: "Só estes destinos" },
        ].map((option) => (
          <label
            key={option.label}
            className="flex min-h-8 cursor-pointer items-center gap-2 self-start text-sm pointer-coarse:min-h-11"
          >
            <input
              type="radio"
              name={name}
              className="size-4 accent-primary outline-offset-2 focus-visible:outline-2 focus-visible:outline-ring dark:scheme-dark"
              checked={now.restricted === option.restricted}
              onChange={() => change({ restricted: option.restricted })}
            />
            {option.label}
          </label>
        ))}
      </fieldset>

      {now.restricted && (
        <HostEditor
          network={network}
          blueprint={{ id, name: blueprint }}
          hosts={now.hosts}
          disabled={save.isPending}
          onChange={(hosts) => change({ hosts })}
        />
      )}
      <GrantedHosts network={network} hosts={now.restricted ? now.hosts : []} />
      {!dirty && network.warnings.length > 0 && (
        <Alert>
          <TriangleAlertIcon aria-hidden />
          <AlertTitle>Pode deixar de funcionar</AlertTitle>
          <AlertDescription>
            <ul className="flex flex-col gap-1">
              {network.warnings.map((w) => (
                <li key={w}>{w}</li>
              ))}
            </ul>
          </AlertDescription>
        </Alert>
      )}
      {failure && !outdated && (
        <p role="alert" className="text-sm text-destructive">
          {save.error?.message}
        </p>
      )}
      {outdated && (
        <p role="alert" className="flex flex-wrap items-center gap-2 text-sm">
          Outra pessoa mudou esta lista. Carregue a atual antes de salvar.
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => {
              setDraft(undefined)
              save.reset()
            }}
          >
            Carregar a atual
          </Button>
        </p>
      )}
      {dirty && (
        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={save.isPending || outdated}>
            {save.isPending && <Spinner data-icon="inline-start" />}
            Salvar rede
          </Button>
          <Button
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={save.isPending}
            onClick={() => {
              setDraft(undefined)
              save.reset()
            }}
          >
            Descartar alterações
          </Button>
        </div>
      )}
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title="Voltar aos destinos da organização?"
        description="As sandboxes deste blueprint, inclusive as abertas, passam a alcançar todos os destinos da organização."
        confirmLabel="Voltar aos da organização"
        onConfirm={() => save.mutate()}
      />
    </form>
  )
}

/** A lista, com o campo que inclui destinos: os da organização são sugeridos. */
function HostEditor({
  network,
  blueprint,
  hosts,
  disabled,
  onChange,
}: {
  network: Network
  blueprint: { id: string; name: string }
  hosts: string[]
  disabled: boolean
  onChange: (hosts: string[]) => void
}) {
  const ids = useId()
  const input = useRef<HTMLInputElement>(null)
  const [typed, setTyped] = useState("")
  const [error, setError] = useState("")
  const available = network.available ?? []
  const left = available.filter((h) => !hosts.includes(h))
  const ofTeams = network.teamHosts?.filter((t) => !hosts.includes(t.host)) ?? []

  const add = () => {
    const host = typedHost(typed)
    if (!host) return setError("Use um domínio, como pypi.org ou *.exemplo.com.")
    if (hosts.length >= MAX_LISTED_HOSTS && !hosts.includes(host)) {
      return setError(`Uma lista tem até ${MAX_LISTED_HOSTS} destinos.`)
    }
    if (!hosts.includes(host)) onChange([...hosts, host])
    setTyped("")
    setError("")
  }

  return (
    <div className="flex flex-col gap-3">
      <Field data-invalid={error !== ""}>
        <FieldLabel htmlFor={`${ids}-host`}>Incluir destino</FieldLabel>
        <div className="flex gap-2">
          <Input
            ref={input}
            id={`${ids}-host`}
            list={`${ids}-available`}
            className="font-mono"
            placeholder="pypi.org ou *.exemplo.com"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            disabled={disabled}
            aria-invalid={error !== ""}
            aria-describedby={`${ids}-help`}
            value={typed}
            onChange={(e) => {
              setTyped(e.target.value)
              setError("")
            }}
            onKeyDown={(e) => {
              if (e.key !== "Enter") return
              e.preventDefault() // Enter inclui; quem salva é o botão
              if (typed.trim()) add()
            }}
          />
          <datalist id={`${ids}-available`}>
            {left.map((h) => (
              <option key={h} value={h} />
            ))}
            {ofTeams.map((t) => (
              <option key={`${t.team} ${t.host}`} value={t.host} label={`${t.host} (time ${t.team})`} />
            ))}
          </datalist>
          <Button variant="outline" className="pointer-coarse:h-11" disabled={disabled || !typed.trim()} onClick={add}>
            Incluir
          </Button>
        </div>
        {error && <FieldError>{error}</FieldError>}
        <FieldDescription id={`${ids}-help`}>
          O campo sugere os destinos que este blueprint alcança. Um de fora fica guardado, e só funciona depois de
          liberado.
        </FieldDescription>
      </Field>
      {hosts.length === 0 && left.length > 0 && left.length <= MAX_LISTED_HOSTS && (
        <Button
          variant="outline"
          size="sm"
          className="self-start pointer-coarse:h-11"
          disabled={disabled}
          onClick={() => onChange(left)}
        >
          Começar com os da organização
        </Button>
      )}
      <HostList
        network={network}
        blueprint={blueprint}
        hosts={hosts}
        disabled={disabled}
        onRemove={(host) => {
          onChange(hosts.filter((h) => h !== host))
          input.current?.focus() // o botão que tinha o foco some com a linha
        }}
      />
    </div>
  )
}

function HostList({
  network,
  blueprint,
  hosts,
  disabled,
  onRemove,
}: {
  network: Network
  /** Com ele, dá para pedir o que a organização não libera. */
  blueprint?: { id: string; name: string }
  hosts: string[]
  disabled?: boolean
  onRemove?: (host: string) => void
}) {
  const list = useRef<HTMLUListElement>(null)
  const [asking, setAsking] = useState("")
  if (hosts.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        Nenhum destino. As sandboxes só falam com o agente e com o git da plataforma.
      </p>
    )
  }
  return (
    <ul
      ref={list}
      tabIndex={-1}
      aria-label="Destinos da lista"
      className="flex max-w-xl flex-col divide-y divide-border border-y border-border outline-none"
    >
      {hosts.map((host) => (
        <li key={host} className="flex min-h-8 items-center gap-3 py-1.5 text-sm">
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="font-mono break-all">{host}</span>
            <HostStatus network={network} host={host} />
            {/* Só do que já foi salvo: o pedido é sobre a lista que vale. */}
            {blueprint &&
              asking !== host &&
              network.hosts.some((h) => h.host === host && ["outside", "team"].includes(h.status)) && (
                <Button
                  variant="outline"
                  size="sm"
                  className="mt-1 self-start pointer-coarse:h-11"
                  aria-label={`Pedir liberação de ${host}`}
                  onClick={() => setAsking(host)}
                >
                  Pedir liberação
                </Button>
              )}
            {blueprint && asking === host && (
              <RequestHost
                targets={[{ blueprintId: blueprint.id, name: blueprint.name }]}
                host={host}
                onClose={() => {
                  setAsking("")
                  list.current?.focus() // o botão que abriu pode não voltar
                }}
              />
            )}
          </div>
          {onRemove && (
            <Button
              variant="ghost"
              size="icon-sm"
              className="ml-auto shrink-0 pointer-coarse:size-11"
              aria-label={`Tirar ${host} da lista`}
              title={`Tirar ${host} da lista`}
              disabled={disabled}
              onClick={() => onRemove(host)}
            >
              <XIcon />
            </Button>
          )}
        </li>
      ))}
    </ul>
  )
}

function HostStatus({ network, host }: { network: Network; host: string }) {
  const known = network.hosts.find((h) => h.host === host)
  // O que acabou de entrar ainda não passou pelo servidor.
  const active = known ? known.status === "active" : reaches(network.available ?? [], host)
  const pending = known?.status === "pending"
  const inTeams = active
    ? []
    : known
      ? (known.teams ?? [])
      : (network.teamHosts ?? []).filter((t) => reaches([t.host], host)).map((t) => t.team)
  const Icon = active
    ? CircleCheckIcon
    : inTeams.length
      ? UsersIcon
      : pending
        ? ClockIcon
        : known
          ? CircleAlertIcon
          : CircleDashedIcon
  const grant = known ? known.granted && known : network.granted.find((g) => reaches([g.host], host))
  const text = grant
    ? `Liberado só aqui, ${untilText(grant.expiresAt)}`
    : active
      ? "Liberado pela organização"
      : inTeams.length
        ? `Só nas sandboxes ${inTeams.length === 1 ? "do time" : "dos times"} ${inTeams.join(", ")}`
        : pending
          ? "Aguardando quem administra"
          : "A organização não libera este destino"
  return (
    <span className="flex items-center gap-1 text-xs text-muted-foreground">
      <Icon aria-hidden className="size-3.5 shrink-0" />
      {text}
    </span>
  )
}

const untilText = (at?: string) => (at ? `até ${day(at)}` : "sem prazo")

/** O que foi liberado só a este blueprint e não aparece na lista. */
function GrantedHosts({ network, hosts }: { network: Network; hosts: string[] }) {
  const extra = network.granted.filter((g) => !reaches(hosts, g.host))
  if (extra.length === 0) return null
  return (
    <div className="flex max-w-xl flex-col gap-1.5 text-sm">
      <p>{hosts.length || network.restricted ? "Liberados a este blueprint, mas fora da lista:" : "E, só aqui:"}</p>
      <ul aria-label="Liberados só a este blueprint" className="flex flex-col gap-1">
        {extra.map((g) => (
          <li key={g.host} className="flex flex-wrap gap-x-2">
            <span className="font-mono break-all">{g.host}</span>
            <span className="text-muted-foreground">{untilText(g.expiresAt)}</span>
          </li>
        ))}
      </ul>
    </div>
  )
}
