import { useEffect, useId, useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CircleAlertIcon, CircleCheckIcon, CircleDashedIcon, TriangleAlertIcon, XIcon } from "lucide-react"
import { toast } from "sonner"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, ApiError, type BlueprintNetwork as Network } from "@/lib/api"
import { MAX_LISTED_HOSTS, reaches, typedHost } from "@/lib/network-hosts"
import { queryKeys } from "@/lib/query-keys"
import { ConfirmDialog } from "./confirm-delete-button"
import { LoadError } from "./load-error"
import { SettingsGroupBlock } from "./settings-section"

/** O que a pessoa mudou e ainda não salvou, com a revisão que ela viu. */
interface Draft {
  restricted: boolean
  hosts: string[]
  revision: number
}

/** Destinos da internet de um blueprint: os da organização, ou só alguns deles. */
export function BlueprintNetwork({ id, onDirty }: { id: string; onDirty: (dirty: boolean) => void }) {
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
          <NetworkForm id={id} network={network.data} onDirty={onDirty} />
        ) : (
          <NetworkSummary network={network.data} />
        ))}
    </SettingsGroupBlock>
  )
}

function NetworkSummary({ network }: { network: Network }) {
  if (!network.restricted) {
    return <p className="text-sm">Usa os destinos da organização.</p>
  }
  return (
    <>
      <p className="text-sm">Só estes destinos:</p>
      <HostList network={network} hosts={network.hosts.map((h) => h.host)} />
    </>
  )
}

function NetworkForm({ id, network, onDirty }: { id: string; network: Network; onDirty: (dirty: boolean) => void }) {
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
          hosts={now.hosts}
          disabled={save.isPending}
          onChange={(hosts) => change({ hosts })}
        />
      )}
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
  hosts,
  disabled,
  onChange,
}: {
  network: Network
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
          </datalist>
          <Button variant="outline" className="pointer-coarse:h-11" disabled={disabled || !typed.trim()} onClick={add}>
            Incluir
          </Button>
        </div>
        {error && <FieldError>{error}</FieldError>}
        <FieldDescription id={`${ids}-help`}>
          O campo sugere os destinos da organização. Um de fora dela fica guardado, mas só funciona quando ela o
          liberar.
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
  hosts,
  disabled,
  onRemove,
}: {
  network: Network
  hosts: string[]
  disabled?: boolean
  onRemove?: (host: string) => void
}) {
  if (hosts.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        Nenhum destino. As sandboxes só falam com o agente e com o git da plataforma.
      </p>
    )
  }
  return (
    <ul aria-label="Destinos da lista" className="flex max-w-xl flex-col divide-y divide-border border-y border-border">
      {hosts.map((host) => (
        <li key={host} className="flex min-h-8 items-center gap-3 py-1.5 text-sm">
          <div className="flex min-w-0 flex-col gap-0.5">
            <span className="font-mono break-all">{host}</span>
            <HostStatus network={network} host={host} />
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
  const Icon = active ? CircleCheckIcon : known ? CircleAlertIcon : CircleDashedIcon
  return (
    <span className="flex items-center gap-1 text-xs text-muted-foreground">
      <Icon aria-hidden className="size-3.5 shrink-0" />
      {active ? "Liberado pela organização" : "A organização não libera este destino"}
    </span>
  )
}
