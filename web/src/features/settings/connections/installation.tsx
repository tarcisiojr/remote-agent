import { useEffect, useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ExternalLinkIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, type AppInstallations, type Connection } from "@/lib/api"
import { ApiError } from "@/lib/api/types"
import { queryKeys } from "@/lib/query-keys"
import { covers } from "@/lib/repo-rule"
import { hostOf, type ScmProvider } from "@/lib/scm"
import { toastError } from "@/lib/toast-error"
import { LoadError } from "../load-error"
import { ConfirmIdentity } from "./confirm-identity"

/** A partir de quantos repositórios a lista ganha um filtro. */
const FILTER_FROM = 8

/** O App que o time pode usar como robô num servidor; sem ele, a conta é por token. */
export function useTeamApp(teamId: string | undefined, provider: ScmProvider, url: string) {
  const query = useQuery({
    queryKey: queryKeys.teamInstallations(teamId ?? ""),
    queryFn: () => api.listTeamInstallations(teamId ?? ""),
    // No GitLab, o robô do time é um token de acesso de projeto ou de grupo.
    enabled: !!teamId && provider === "github",
    // A pessoa instala o App em outra aba e volta.
    staleTime: 0,
    refetchOnWindowFocus: true,
  })
  return {
    pending: query.isPending && query.fetchStatus !== "idle",
    // Sem resposta nenhuma: não dá para dizer que falta o App, nem para supor que é por token.
    error: query.data ? null : query.error,
    retry: () => void query.refetch(),
    app: query.data?.items.find((a) => a.provider === provider && hostOf(a.baseUrl) === hostOf(url)),
  }
}

/** O que a pessoa escolhe de um App instalado: onde e em quais repositórios. */
export function useInstallation(teamId: string, app: AppInstallations | undefined, current?: Connection) {
  const [place, setPlace] = useState(0)
  const [chosen, setChosen] = useState<string[] | null>(null)
  const usable = app?.installations.filter((i) => !i.suspended) ?? []
  const installationId =
    place || (usable.find((i) => i.id === current?.installationId) ?? (usable.length === 1 ? usable[0] : undefined))?.id
  const repos = useQuery({
    queryKey: queryKeys.installationRepos(teamId, app?.id ?? "", installationId ?? 0),
    queryFn: () =>
      api.listInstallationRepositories(teamId, { appId: app?.id ?? "", installationId: installationId ?? 0 }),
    enabled: !!app && !!installationId,
    staleTime: 0,
  })
  const host = hostOf(app?.baseUrl ?? "") ?? ""
  const found = repos.data?.items ?? []
  const rule = current?.repositories.only ?? []
  // A lista cortada não diz que a pessoa não administra o que faltou: o repositório da conta
  // fica, e o servidor confere cada um ao salvar. Um grupo não vale numa conta por App.
  const unseen = repos.data?.more
    ? rule
        .filter((entry) => entry.split("/").length === 3 && !found.some((path) => covers(entry, `${host}/${path}`)))
        .map((entry) => entry.slice(host.length + 1))
    : []
  const items = [...unseen, ...found]
  // O que a conta já alcança vem marcado; um grupo vira os repositórios dele.
  const selected = chosen ?? items.filter((path) => rule.some((entry) => covers(entry, `${host}/${path}`)))
  return {
    app,
    installationId,
    setPlace: (id: number) => {
      setPlace(id)
      setChosen(null)
    },
    repos,
    items,
    unseen,
    selected,
    toggle: (path: string) =>
      setChosen(selected.includes(path) ? selected.filter((p) => p !== path) : [...selected, path]),
    /** Entradas da lista atual que a pessoa não administra: elas saem. */
    lost: repos.data
      ? rule
          .filter((entry) => !items.some((path) => covers(entry, `${host}/${path}`)))
          .map((e) => e.slice(host.length + 1))
      : [],
    ready: !app?.problem && !!installationId && selected.length > 0,
    choice: { appId: app?.id ?? "", installationId: installationId ?? 0 },
    only: selected.map((path) => `${host}/${path}`),
  }
}

type Installing = ReturnType<typeof useInstallation>

/** Onde o App está instalado e em quais repositórios o time o usa. */
export function InstallationFields({
  id,
  installing,
  retry,
}: {
  id: string
  installing: Installing
  retry: () => void
}) {
  const { app, installationId, repos } = installing
  if (!app) return null
  if (app.problem) return <LoadError what="as instalações do App" error={new Error(app.problem)} onRetry={retry} />
  const host = <span className="font-mono">{hostOf(app.baseUrl)}</span>
  if (!app.connected) {
    return (
      <p role="status" className="text-sm">
        Conecte antes a sua conta em {host}, em Configurações → Contas de código, autorizando a aplicação. É com ela que
        a plataforma confere quais repositórios você administra.
      </p>
    )
  }
  if (app.installations.length === 0) {
    return (
      <div role="status" className="flex flex-col items-start gap-1 text-sm">
        <p>O App ainda não está instalado em nenhum repositório que você alcança em {host}.</p>
        <InstallLink url={app.installUrl} />
      </div>
    )
  }
  return (
    <>
      <Field>
        <FieldLabel htmlFor={`${id}-place`}>Onde o App está instalado</FieldLabel>
        <OptionSelect
          id={`${id}-place`}
          options={app.installations.map((i) => ({
            value: String(i.id),
            label: i.account,
            unavailable: i.suspended ? "suspensa no servidor" : undefined,
          }))}
          value={installationId ? String(installationId) : ""}
          placeholder="Escolha a organização ou a conta"
          onChange={(v) => installing.setPlace(Number(v))}
        />
        <InstallLink url={app.installUrl} />
      </Field>
      {!!installationId && repos.isPending && <Skeleton className="h-24 w-full" />}
      {repos.isError && <LoadError what="os repositórios" error={repos.error} onRetry={() => void repos.refetch()} />}
      {repos.data && <RepoChecklist id={`${id}-repos`} installing={installing} />}
    </>
  )
}

function InstallLink({ url }: { url?: string }) {
  if (!url) return null
  return (
    <a
      href={url}
      target="_blank"
      rel="noreferrer"
      className="inline-flex items-center gap-1 self-start text-[0.8rem] font-medium text-primary underline-offset-4 hover:underline pointer-coarse:min-h-11"
    >
      Instalar o App ou incluir repositórios
      <ExternalLinkIcon aria-hidden className="size-3.5" />
      <span className="sr-only">(abre em outra aba)</span>
    </a>
  )
}

function RepoChecklist({ id, installing }: { id: string; installing: Installing }) {
  const { repos, items, unseen, selected, toggle, lost } = installing
  const [filter, setFilter] = useState("")
  const shown = items.filter((path) => path.toLowerCase().includes(filter.trim().toLowerCase()))
  if (items.length === 0) {
    return (
      <p role="status" className="text-sm">
        Você não administra nenhum repositório desta instalação. Peça a quem administra que cadastre a conta.
      </p>
    )
  }
  return (
    <fieldset className="flex min-w-0 flex-col gap-2">
      <legend className="mb-2 text-sm font-medium">Repositórios em que os agentes trabalham</legend>
      <FieldDescription>
        Só aparecem os que você administra. Cada operação usa um acesso de cerca de uma hora, só do repositório dela.
      </FieldDescription>
      {items.length > FILTER_FROM && (
        <Input
          aria-label="Filtrar repositórios"
          placeholder="Filtrar"
          className="font-mono"
          autoCapitalize="none"
          spellCheck={false}
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
          // Enter enviaria o formulário no meio da escolha.
          onKeyDown={(e) => e.key === "Enter" && e.preventDefault()}
        />
      )}
      <ul className="flex max-h-72 flex-col divide-y divide-border overflow-y-auto border-y border-border">
        {shown.map((path) => (
          <li key={path}>
            <label
              htmlFor={`${id}-${path}`}
              className="flex min-h-8 cursor-pointer items-center gap-2.5 px-1 py-1.5 font-mono text-xs wrap-anywhere hover:bg-accent pointer-coarse:min-h-11"
            >
              <Checkbox id={`${id}-${path}`} checked={selected.includes(path)} onCheckedChange={() => toggle(path)} />
              {path}
            </label>
          </li>
        ))}
        {shown.length === 0 && <li className="px-1 py-2 text-sm text-muted-foreground">Nenhum com este nome.</li>}
      </ul>
      <p aria-live="polite" className="text-sm text-muted-foreground">
        {selected.length === 0
          ? "Escolha pelo menos um."
          : selected.length === 1
            ? "1 escolhido."
            : `${selected.length} escolhidos.`}
        {repos.data?.more && " A lista é longa e nem todos aparecem."}
      </p>
      {unseen.length > 0 && (
        <p className="text-sm">
          Já eram da conta e não apareceram na lista. Os marcados continuam nela, depois de conferidos ao salvar:{" "}
          <span className="font-mono text-xs wrap-anywhere">{unseen.join(", ")}</span>
        </p>
      )}
      {lost.length > 0 && (
        <p className="text-sm">
          Saem da lista, porque você não os administra ou o App não está neles:{" "}
          <span className="font-mono text-xs wrap-anywhere">{lost.join(", ")}</span>
        </p>
      )}
    </fieldset>
  )
}

/** Passa uma conta do time para o App instalado, ou confirma a instalação da que parou. */
export function InstallationForm({ connection: c, onDone }: { connection: Connection; onDone: () => void }) {
  const teamId = c.teamId ?? ""
  const queryClient = useQueryClient()
  const { pending, app, error, retry } = useTeamApp(teamId, c.provider, c.baseUrl)
  const installing = useInstallation(teamId, app, c)
  const [identity, setIdentity] = useState("")
  const save = useMutation({
    mutationFn: (confirm: boolean) =>
      api.reinstallTeamAccount(teamId, c.id, {
        ...installing.choice,
        repositories: { all: false, only: installing.only, previous: c.repositories },
        ...(confirm && { confirm }),
      }),
    onSuccess: async (saved) => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.connections })
      toast.success(`Conta do time pelo App, como @${saved.username}`)
      onDone()
    },
    onError: async (err) => {
      if (err instanceof ApiError && err.code === "identity_change") {
        setIdentity(err.message)
        return
      }
      toastError("Não foi possível usar o App instalado")(err)
      if (err instanceof ApiError && err.status === 409) {
        await queryClient.invalidateQueries({ queryKey: queryKeys.connections })
      }
    },
  })
  const ready = installing.ready && !save.isPending
  // O botão que abriu sai da tela: o foco vem para cá.
  const form = useRef<HTMLFormElement>(null)
  useEffect(() => form.current?.focus(), [])
  return (
    <form
      ref={form}
      tabIndex={-1}
      className="max-w-md outline-none"
      aria-label={`GitHub App de ${c.name}`}
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) save.mutate(false)
      }}
    >
      <FieldGroup>
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          {c.name} continua a mesma conta: as sandboxes e os gatilhos que a usam não mudam.
          {(c.auth ?? "token") === "token" && " O token dela sai do cofre; revogue-o no servidor depois."}
        </p>
        {pending ? (
          <Skeleton className="h-20 w-full" />
        ) : error ? (
          <LoadError what="as instalações do App" error={error} onRetry={retry} />
        ) : app ? (
          <InstallationFields id={`${c.id}-app`} installing={installing} retry={retry} />
        ) : (
          <p role="status" className="text-sm">
            O GitHub App deste servidor não tem a chave privada cadastrada. Peça a quem administra a plataforma, em
            Acesso.
          </p>
        )}
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready}>
            {save.isPending && <Spinner data-icon="inline-start" />}
            {c.reconnect ? "Confirmar instalação" : c.auth === "installation" ? "Salvar" : "Usar o App instalado"}
          </Button>
          <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onDone}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
      <ConfirmIdentity
        title="Esta conta passa a ser outra?"
        message={identity}
        action="Trocar a identidade"
        onCancel={() => setIdentity("")}
        onConfirm={() => {
          setIdentity("")
          save.mutate(true)
        }}
      >
        O que o time publicar daqui em diante sai com o nome do App. O que já foi publicado não muda.
      </ConfirmIdentity>
    </form>
  )
}
