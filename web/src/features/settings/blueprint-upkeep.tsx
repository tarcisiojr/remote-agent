import { useId, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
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
import { api, type BlueprintDetail, type BlueprintUpkeep, type BlueprintUpkeepRequest } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { validateRepoUrl } from "@/lib/repo-url"
import { toastError } from "@/lib/toast-error"
import { activeRun, RunHistory, useRuns } from "./blueprint-runs"
import { LoadError } from "./load-error"
import { SettingsGroupBlock } from "./settings-section"
import { PolicySwitch } from "./teams/policy-switch"

/** Como o blueprint é mantido: o teste antes de publicar e o que já rodou. */
export function BlueprintUpkeepBlock({ detail }: { detail: BlueprintDetail }) {
  const upkeep = useQuery({ queryKey: queryKeys.upkeep(detail.id), queryFn: () => api.getUpkeep(detail.id) })
  const runs = useRuns(detail.id)
  const failed = upkeep.error ?? runs.error
  // Quem só vê não tem o que ligar: sem teste nem histórico, o bloco não diz nada.
  if (upkeep.data && !upkeep.data.editable && !upkeep.data.test && !runs.data?.length) return null
  return (
    <SettingsGroupBlock
      title="Manutenção"
      action={
        upkeep.data?.editable &&
        upkeep.data.test && <TestNow blueprintId={detail.id} busy={!!activeRun(runs.data) || runs.isPending} />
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

function TestNow({ blueprintId, busy }: { blueprintId: string; busy: boolean }) {
  const queryClient = useQueryClient()
  const start = useMutation({
    mutationFn: () => api.startRun(blueprintId, "test"),
    onSuccess: () => {
      toast.success("Teste pedido", { description: "Usa a sua conta e uma vaga entre as suas sandboxes." })
      return queryClient.invalidateQueries({ queryKey: queryKeys.blueprintRuns(blueprintId) })
    },
    onError: toastError("Não foi possível testar"),
  })
  return (
    <Button
      variant="outline"
      size="sm"
      className="pointer-coarse:h-11"
      disabled={busy || start.isPending}
      onClick={() => start.mutate()}
    >
      Testar agora
    </Button>
  )
}

function useSaveUpkeep(blueprintId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (req: BlueprintUpkeepRequest) => api.setUpkeep(blueprintId, req),
    onSuccess: (saved) => queryClient.setQueryData(queryKeys.upkeep(blueprintId), saved),
    onError: toastError("Não foi possível mudar a manutenção"),
  })
}

function UpkeepOptions({ detail, upkeep }: { detail: BlueprintDetail; upkeep: BlueprintUpkeep }) {
  const save = useSaveUpkeep(detail.id)
  const [assuming, setAssuming] = useState(false)
  const { test, checks, repoUrl = "", branch = "", connectionId, responsible, editable } = upkeep
  const lentByOther = !!responsible && !responsible.me
  return (
    <div className="flex flex-col gap-4">
      <PolicySwitch
        label="Testar antes de publicar"
        help="Cada versão abre uma sandbox de teste. Se algo falhar, a versão atual continua valendo."
        checked={save.isPending ? save.variables.test : test}
        disabled={!editable || save.isPending}
        onChange={(on) => save.mutate({ test: on, repoUrl, branch, connectionId })}
      />
      {test && (
        <>
          <Checks commands={checks} />
          {editable && lentByOther && (
            <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm">
              <p className="min-w-0">
                Mantido por {responsible.name}.{" "}
                {repoUrl && (
                  <>
                    O teste lê <code className="break-all">{repoUrl.replace(/^https:\/\//, "")}</code>
                    {branch && (
                      <>
                        , em <code className="break-all">{branch}</code>
                      </>
                    )}
                    .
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
        </>
      )}
    </div>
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
  const save = useSaveUpkeep(detail.id)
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
            test: upkeep.test,
            repoUrl,
            branch: repoUrl ? branch.trim() : "",
            connectionId,
            assume: assume || undefined,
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
