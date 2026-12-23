import { useEffect, useId, useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { TriangleAlertIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { RepoBlocked } from "@/features/connections/account-field"
import { RepoUrlInput } from "@/features/connections/repo-search"
import { useAccountChoice } from "@/features/connections/use-connections"
import { api, type BlueprintDetail, type BlueprintRun, type BlueprintUpkeep } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { validateRepoUrl } from "@/lib/repo-url"
import { toastError } from "@/lib/toast-error"
import { activeRun, RunHistory, useRuns } from "./blueprint-runs"
import { InForceFiles, onlyWorkspace, RefreshOptions } from "./blueprint-refresh"
import { LoadError } from "./load-error"
import { SettingsGroupBlock } from "./settings-section"
import { PolicySwitch } from "./teams/policy-switch"
import { useSaveUpkeep } from "./use-upkeep"

/** Como o blueprint é mantido: o teste antes de publicar e o que já rodou. */
export function BlueprintUpkeepBlock({ detail }: { detail: BlueprintDetail }) {
  const upkeep = useQuery({ queryKey: queryKeys.upkeep(detail.id), queryFn: () => api.getUpkeep(detail.id) })
  const runs = useRuns(detail.id)
  // Outra versão em vigor, ou o fim de uma rodada, muda o que dá para fazer e pode parar as atualizações.
  const moment = `${detail.version ?? 0} ${activeRun(runs.data)?.id ?? ""}`
  const read = useRef(moment)
  const { refetch } = upkeep
  useEffect(() => {
    if (read.current === moment) return
    read.current = moment
    void refetch()
  }, [moment, refetch])
  const failed = upkeep.error ?? runs.error
  // Quem só vê não tem o que ligar: sem teste nem histórico, o bloco não diz nada.
  if (upkeep.data && !upkeep.data.editable && !upkeep.data.test && !runs.data?.length) return null
  return (
    <SettingsGroupBlock
      title="Manutenção"
      action={
        upkeep.data?.editable &&
        upkeep.data.test && (
          <RunNow blueprintId={detail.id} upkeep={upkeep.data} busy={!!activeRun(runs.data) || runs.isPending} />
        )
      }
    >
      {upkeep.isPending && <Skeleton className="h-16 w-full" />}
      {failed && (
        <LoadError
          what="a manutenção"
          error={failed}
          onRetry={() => void Promise.all([upkeep.refetch(), runs.refetch()])}
        />
      )}
      {upkeep.data && <UpkeepOptions detail={detail} upkeep={upkeep.data} />}
      {runs.data && <RunHistory detail={detail} runs={runs.data} />}
    </SettingsGroupBlock>
  )
}

/** O repositório como as pessoas o escrevem, sem o protocolo. */
function RepoName({ url }: { url: string }) {
  return <code className="break-all">{url.replace(/^https:\/\//, "")}</code>
}

/** O que a conta de quem cria a versão vai ler, quando foi outra pessoa que escolheu. */
export function TestRepoNote({ upkeep, when }: { upkeep?: BlueprintUpkeep; when: string }) {
  if (!upkeep?.test || !upkeep.repoUrl || upkeep.responsible?.me) return null
  return (
    <p className="max-w-[65ch] text-sm text-muted-foreground">
      {when}, o teste lê <RepoName url={upkeep.repoUrl} /> com a sua conta de código.
    </p>
  )
}

function RunNow({ blueprintId, upkeep, busy }: { blueprintId: string; upkeep: BlueprintUpkeep; busy: boolean }) {
  const queryClient = useQueryClient()
  const start = useMutation({
    mutationFn: (kind: BlueprintRun["kind"]) => api.startRun(blueprintId, kind, upkeep.repoUrl),
    onSuccess: (_, kind) => {
      toast.success(kind === "test" ? "Teste pedido" : "Atualização pedida", {
        description: "Usa a sua conta e uma vaga entre as suas sandboxes.",
      })
      return queryClient.invalidateQueries({ queryKey: queryKeys.blueprints })
    },
    onError: (err, kind) => {
      toastError(kind === "test" ? "Não foi possível testar" : "Não foi possível atualizar")(err)
      return queryClient.invalidateQueries({ queryKey: queryKeys.upkeep(blueprintId) })
    },
  })
  const button = (kind: BlueprintRun["kind"], label: string) => (
    <Button
      variant="outline"
      size="sm"
      className="pointer-coarse:h-11"
      disabled={busy || start.isPending}
      onClick={() => start.mutate(kind)}
    >
      {label}
    </Button>
  )
  const only = onlyWorkspace(upkeep)
  return (
    <div className="flex flex-wrap gap-2">
      {button("test", "Testar agora")}
      {upkeep.refreshable &&
        (!only || upkeep.repoUrl) &&
        button(only || upkeep.workspace ? "workspace" : "image", "Atualizar agora")}
    </div>
  )
}

function UpkeepOptions({ detail, upkeep }: { detail: BlueprintDetail; upkeep: BlueprintUpkeep }) {
  const save = useSaveUpkeep(detail.id, upkeep)
  const [assuming, setAssuming] = useState(false)
  const { test, refresh, checks, repoUrl = "", branch = "", connectionId, responsible, editable } = upkeep
  const lentByOther = !!responsible && !responsible.me
  return (
    <div className="flex flex-col gap-4">
      <PolicySwitch
        label="Testar antes de publicar"
        help={`Cada versão abre uma sandbox de teste. Se algo falhar, a versão atual continua valendo.${refresh ? " Desligar o teste desliga também a atualização automática." : ""}`}
        checked={save.isPending ? (save.variables.test ?? test) : test}
        disabled={!editable || save.isPending}
        onChange={(on) => save.mutate(on ? { test: on } : { test: on, refresh: false })}
      />
      {test && upkeep.noRoom && <NoRoomNote whose={upkeep.noRoom} />}
      {test && (
        <>
          <Checks commands={checks} />
          {editable && lentByOther && (
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm">
              <p className="min-w-0">
                Mantido por {responsible.name}.{" "}
                {repoUrl && (
                  <>
                    O teste lê <RepoName url={repoUrl} />
                    {branch && (
                      <>
                        , em <code className="break-all">{branch}</code>
                      </>
                    )}
                    . O que você salva ou pede agora o lê com a sua conta de código.
                  </>
                )}
              </p>
              {!assuming && (
                <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setAssuming(true)}>
                  Assumir com a minha conta
                </Button>
              )}
            </div>
          )}
          {editable && (!lentByOther || assuming) && (
            <RepoForm
              // Salvo, o formulário recomeça do que ficou.
              key={`${repoUrl} ${branch} ${connectionId ?? ""}`}
              detail={detail}
              upkeep={upkeep}
              assume={lentByOther}
              onClose={() => setAssuming(false)}
            />
          )}
          <RefreshOptions
            blueprintId={detail.id}
            latestVersion={detail.latestVersion}
            upkeep={upkeep}
            onAssume={assuming ? undefined : () => setAssuming(true)}
          />
        </>
      )}
    </div>
  )
}

/** Com o limite de uma ligada, o teste espera para sempre: ele só usa a vaga que sobra. */
function NoRoomNote({ whose }: { whose: NonNullable<BlueprintUpkeep["noRoom"]> }) {
  return (
    <p role="status" className="flex max-w-[65ch] items-start gap-2 text-sm text-pretty">
      <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
      <span>
        Com a sua conta, o teste nunca abre: {whose === "team" ? "o time" : "cada pessoa"} pode ter uma sandbox ligada,
        e o teste precisa de um limite de duas ou mais.
      </span>
    </p>
  )
}

function Checks({ commands }: { commands: string[] }) {
  if (commands.length === 0) {
    return (
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        O teste confere se a sandbox abre e se a preparação termina. Para conferir mais, inclua <code>checks</code> em{" "}
        <code className="break-words">customizations.remote-agents</code>, no devcontainer.json.
      </p>
    )
  }
  return (
    <div className="flex max-w-[65ch] flex-col gap-1 text-sm">
      <p className="text-muted-foreground">Depois da preparação, o teste roda, nesta ordem:</p>
      <ol className="flex flex-col gap-0.5 font-mono text-xs">
        {commands.map((c, i) => (
          <li key={i} className="break-words">
            {c}
          </li>
        ))}
      </ol>
    </div>
  )
}

/** O repositório que o teste clona e a conta que o lê, sempre de quem escolhe. */
function RepoForm({
  detail,
  upkeep,
  assume,
  onClose,
}: {
  detail: BlueprintDetail
  upkeep: BlueprintUpkeep
  assume: boolean
  onClose: () => void
}) {
  const ids = useId()
  const save = useSaveUpkeep(detail.id, upkeep)
  const before = { repoUrl: upkeep.repoUrl ?? "", branch: upkeep.branch ?? "", connectionId: upkeep.connectionId ?? "" }
  const [repo, setRepo] = useState(before.repoUrl)
  const [branch, setBranch] = useState(before.branch)
  const repoUrl = repo.trim()
  const error = validateRepoUrl(repoUrl)
  const account = useAccountChoice(repoUrl, repoUrl === before.repoUrl ? before.connectionId : "", detail.teamId, {
    unattended: true,
    existing: true,
  })
  // A do time não serve: o teste lê com a identidade de uma pessoa.
  const own = account.candidates.filter((c) => !c.teamId)
  const chosen = own.find((c) => c.id === account.selected) ?? (own.length === 1 && !account.gone ? own[0] : undefined)
  const connectionId = chosen?.id ?? ""
  const dirty =
    repoUrl !== before.repoUrl ||
    branch.trim() !== before.branch ||
    (!!connectionId && connectionId !== before.connectionId)
  const valid = !error && !account.blocked && (own.length === 0 || !!chosen)
  return (
    <form
      className="max-w-xl"
      aria-label="Repositório do teste"
      onSubmit={(e) => {
        e.preventDefault()
        if (!valid) return
        save.mutate(
          {
            repoUrl,
            branch: repoUrl ? branch.trim() : "",
            connectionId,
            assume: assume || undefined,
            // Sem Dockerfile, é o que há para atualizar.
            ...(assume && upkeep.refresh && onlyWorkspace(upkeep) && { workspace: true }),
          },
          {
            onSuccess: () => {
              toast.success(assume ? "Manutenção assumida" : "Repositório do teste salvo")
              onClose()
            },
          }
        )
      }}
    >
      <FieldGroup>
        <Field data-invalid={error ? true : undefined}>
          <FieldLabel htmlFor={`${ids}-repo`}>Repositório do teste (opcional)</FieldLabel>
          <RepoUrlInput
            id={`${ids}-repo`}
            placeholder="https://github.com/grupo/projeto"
            value={repo}
            onChange={setRepo}
            teamId={detail.teamId}
            aria-invalid={error ? true : undefined}
          />
          {error && <FieldError>{error}</FieldError>}
          <RepoBlocked reason={account.blocked} />
          <FieldDescription>
            O teste não recebe suas variáveis de ambiente. Pacotes privados que dependem delas não serão instalados.
          </FieldDescription>
        </Field>
        {repoUrl !== "" && !error && (
          <Field>
            <FieldLabel htmlFor={`${ids}-branch`}>Branch (opcional)</FieldLabel>
            <Input
              id={`${ids}-branch`}
              className="font-mono"
              placeholder="A padrão do repositório"
              autoCapitalize="none"
              spellCheck={false}
              value={branch}
              onChange={(e) => setBranch(e.target.value)}
            />
          </Field>
        )}
        {own.length > 0 && (
          <Field>
            <FieldLabel htmlFor={`${ids}-account`}>Conta de código</FieldLabel>
            <OptionSelect
              id={`${ids}-account`}
              options={own.map((c) => ({ value: c.id, label: c.name }))}
              value={connectionId}
              onChange={account.pick}
              placeholder="Escolha a conta"
            />
            <FieldDescription>O teste a usa só para ler este repositório.</FieldDescription>
          </Field>
        )}
        {repoUrl !== "" && (account.missing || (account.candidates.length > 0 && own.length === 0)) && (
          <FieldDescription>
            Você não tem uma conta de código neste servidor: o teste só consegue ler um repositório público.
          </FieldDescription>
        )}
        {assume && upkeep.refresh && (
          <>
            <FieldDescription>
              As atualizações automáticas passam a rodar com a sua conta e a contar nos seus limites, mesmo quando outra
              pessoa edita este blueprint. Elas usam estes arquivos:
            </FieldDescription>
            <InForceFiles upkeep={upkeep} />
          </>
        )}
        {(dirty || assume) && (
          <div className="flex flex-wrap gap-2">
            <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!valid || save.isPending}>
              {save.isPending && <Spinner data-icon="inline-start" />}
              {assume ? "Assumir a manutenção" : "Salvar repositório"}
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={save.isPending}
              onClick={() => {
                setRepo(before.repoUrl)
                setBranch(before.branch)
                account.pick("")
                onClose()
              }}
            >
              Cancelar
            </Button>
          </div>
        )}
      </FieldGroup>
    </form>
  )
}
