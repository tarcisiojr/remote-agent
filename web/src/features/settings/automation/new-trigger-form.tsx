import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { AUTO_BLUEPRINT, blueprintItems, describeBlueprint } from "@/lib/blueprint-choice"
import { AccountField, RepoBlocked } from "@/features/connections/account-field"
import { RepoUrlInput } from "@/features/connections/repo-search"
import { useAccountChoice, useConnections } from "@/features/connections/use-connections"
import { useSuggestion } from "@/features/playbooks/use-suggestion"
import { useWork, WorkField } from "@/features/playbooks/work-field"
import { TeamField } from "@/features/teams/team-field"
import { OwnVariablesField } from "@/features/variables/own-variables-field"
import { api, type Trigger, type TriggerListen, type TriggerPlaybook } from "@/lib/api"
import { NO_VARIABLES, validChoice } from "@/lib/own-variables"
import { incomplete, workRequest, type Work } from "@/lib/playbooks"
import { parseUsernames, repoProvider } from "@/lib/scm"
import { sourceName, type ToolSource } from "@/lib/trigger-source"
import { validateRepoUrl } from "@/lib/repo-url"
import { DEFAULT_MENTION } from "../listen"
import { ListenField } from "../listen-field"
import { PERMISSION_MODES } from "../permission-modes"
import { TaskAgentField, taskAgentOf, usesPermissionMode, useTaskAgents } from "../task-agent-field"
import type { TriggerDraft } from "../duplicate/drafts"
import { useCommanding } from "./commanding"
import { fixChoice, fixOf } from "./fix"
import { FixField } from "./fix-field"
import { printsChoice, printsOf } from "./prints"
import { PrintsField } from "./prints-field"
import { reviewChoice, reviewOf } from "./review"
import { ReviewField } from "./review-field"
import { InstructionsField, AllowedUsersField } from "./trigger-fields"
import { OptionSelect } from "@/components/option-select"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** De onde vêm os eventos; o servidor do repositório sai da própria URL. */
const SOURCES = [
  { value: "repo", label: "GitLab ou GitHub" },
  { value: "grafana", label: "Grafana" },
  { value: "datadog", label: "Datadog" },
  { value: "custom", label: "Outra ferramenta" },
] as const

export function NewTriggerForm({
  copy,
  onCancel,
  onCreated,
}: {
  copy?: {
    from: string
    draft: TriggerDraft
    detached?: string
    teamAccount?: string
    playbook?: TriggerPlaybook | null
  }
  onCancel: () => void
  onCreated: (trigger: Trigger) => void
}) {
  const queryClient = useQueryClient()
  const from = copy?.draft
  // Um gatilho não tem pausa: na cópia, ligá-lo é uma escolha da pessoa.
  const [live, setLive] = useState(!copy)
  const blueprints = useQuery({
    queryKey: queryKeys.blueprints,
    queryFn: () => api.listBlueprints(),
  })
  const [source, setSource] = useState<ToolSource | "repo">(from?.source ?? "repo")
  const [name, setName] = useState(from?.name ?? "")
  const [repoUrl, setRepoUrl] = useState(from?.repoUrl ?? "")
  const [repoTouched, setRepoTouched] = useState(false)
  const [label, setLabel] = useState(from?.label || "agent")
  const [mode, setMode] = useState(from?.permissionMode ?? "bypassPermissions")
  const [blueprint, setBlueprint] = useState(from?.blueprint ?? AUTO_BLUEPRINT)
  const [agent, setAgent] = useState(from?.agent ?? "")
  const agents = useTaskAgents()
  const [users, setUsers] = useState(from?.allowedUsers.join(", ") ?? "")
  const [work, setWork] = useState<Work>({ instructions: from?.instructions ?? "", playbook: from?.playbook })
  const pinned = copy?.playbook ? { choice: copy.playbook, content: copy.playbook.content } : undefined
  const { content } = useWork(work, pinned)
  const suggestRepo = useSuggestion(repoUrl, "", setRepoUrl)
  const suggestBlueprint = useSuggestion(blueprint, AUTO_BLUEPRINT, setBlueprint)
  const suggestAgent = useSuggestion(agent, "", setAgent)
  const [listen, setListen] = useState<TriggerListen>(from?.listen || "task")
  const [mention, setMention] = useState(from?.mention || DEFAULT_MENTION)
  const [review, setReview] = useState(reviewChoice(from?.review))
  const [fix, setFix] = useState(fixChoice(from?.fix))
  const [prints, setPrints] = useState(printsChoice(from?.prints))
  // A cópia também nasce com nenhuma: levar uma credencial é uma escolha feita olhando para ela.
  const [variables, setVariables] = useState(NO_VARIABLES)
  const [teamId, setTeamId] = useState(from?.teamId ?? "")
  const provider = repoProvider(repoUrl.trim(), useConnections().data)
  const sameRepo = from?.repoUrl === repoUrl.trim()
  const account = useAccountChoice(repoUrl.trim(), sameRepo ? from.connectionId : "", teamId, {
    unattended: true,
    prefer: sameRepo ? copy?.teamAccount : "",
  })
  const repoError = validateRepoUrl(repoUrl.trim())
  const shownRepoError = repoTouched ? repoError : null
  const tool = source === "repo" ? null : source
  const connectionId = account.picked ?? ((copy && account.selected) || undefined)
  const publishes = !tool && provider !== "github" && prints !== "off"
  const audience = useQuery({
    queryKey: queryKeys.printAudience(repoUrl.trim(), teamId, connectionId),
    queryFn: () => api.getPrintAudience({ repoUrl: repoUrl.trim(), teamId: teamId || undefined, connectionId }),
    enabled: publishes && !!repoUrl.trim() && !repoError && !account.undecided && !account.blocked,
    gcTime: 0,
    staleTime: 0,
    retry: false,
  })
  const commanding = useCommanding(!tool && !!account.robot, repoUrl.trim(), teamId, parseUsernames(users))
  const valid =
    live &&
    validChoice(variables) &&
    (!publishes || (!!audience.data && !audience.isFetching)) &&
    !commanding?.nobody &&
    !(account.gone && !account.picked && account.candidates.length > 0) &&
    !repoError &&
    !account.undecided &&
    !account.blocked &&
    !incomplete(work, content, tool === "custom") &&
    (tool ? !!name.trim() : !!repoUrl)

  const create = useMutation({
    mutationFn: () =>
      api.createTrigger({
        ...(tool
          ? { source: tool, name: name.trim() }
          : {
              label: label.trim(),
              allowedUsers: parseUsernames(users),
              listen,
              mention: mention.trim(),
              review: reviewOf(review),
              fix: fixOf(fix),
              prints: publishes ? printsOf(prints, audience.data?.audience) : undefined,
            }),
        repoUrl: repoUrl.trim(),
        blueprint,
        agent,
        permissionMode: mode,
        ...workRequest(work),
        waitDays: from?.waitDays,
        connectionId,
        teamId: teamId || undefined,
        variables,
      }),
    onSuccess: async (t) => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.triggers })
      onCreated(t)
    },
    onError: (error) => {
      toastError("Não foi possível criar o gatilho")(error)
      if (publishes) void audience.refetch()
    },
  })

  const bpItems = blueprintItems(blueprints.data)
  const bpDescription = describeBlueprint(blueprint, blueprints.data)
  return (
    <form
      className="max-w-xl"
      aria-label={copy ? `Duplicar o gatilho de ${copy.from}` : "Novo gatilho"}
      onSubmit={(e) => {
        e.preventDefault()
        if (valid) create.mutate()
      }}
    >
      <FieldGroup>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field>
            <FieldLabel htmlFor="trigger-source">Quem envia os eventos</FieldLabel>
            <OptionSelect
              id="trigger-source"
              options={SOURCES}
              value={source}
              onChange={(v) => setSource(v as ToolSource | "repo")}
            />
          </Field>
          {tool && (
            <Field>
              <FieldLabel htmlFor="trigger-name">Nome</FieldLabel>
              <Input
                id="trigger-name"
                maxLength={80}
                placeholder="Alertas de produção"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
          )}
        </div>
        <Field data-invalid={shownRepoError ? true : undefined}>
          <FieldLabel htmlFor="trigger-repo">{tool ? "Repositório (opcional)" : "Repositório"}</FieldLabel>
          <RepoUrlInput
            id="trigger-repo"
            placeholder="https://github.com/grupo/projeto"
            value={repoUrl}
            onChange={setRepoUrl}
            teamId={teamId}
            onBlur={() => setRepoTouched(true)}
            aria-invalid={shownRepoError ? true : undefined}
          />
          {shownRepoError && <FieldError>{shownRepoError}</FieldError>}
          <RepoBlocked reason={account.blocked} />
          {account.missing && (
            <FieldDescription>
              Nenhuma conta de código conectada neste servidor. O agente precisa de uma para enviar o código.
            </FieldDescription>
          )}
          {tool && !repoUrl && (
            <FieldDescription>
              Com ele, o agente recebe o código e pode abrir um MR ou PR com a correção.
            </FieldDescription>
          )}
        </Field>
        <AccountField
          id="trigger-account"
          choice={account}
          credit={tool ? "O MR ou PR diz que você autorizou." : "O MR ou PR diz a pedido de quem foi."}
        />
        <div className="grid gap-4 sm:grid-cols-2">
          {!tool && (
            <Field>
              <FieldLabel htmlFor="trigger-label">Label que inicia a tarefa</FieldLabel>
              <Input id="trigger-label" value={label} onChange={(e) => setLabel(e.target.value)} />
            </Field>
          )}
          <Field>
            <FieldLabel htmlFor="trigger-blueprint">Blueprint</FieldLabel>
            <OptionSelect
              id="trigger-blueprint"
              options={bpItems}
              value={blueprint}
              onChange={setBlueprint}
              placeholder="Escolha"
            />
            {bpDescription && <FieldDescription>{bpDescription}</FieldDescription>}
          </Field>
          <TaskAgentField id="trigger-agent" agents={agents} value={agent} onChange={setAgent} />
          {usesPermissionMode(agent, agents) && (
            <Field className={tool ? "sm:col-span-2" : undefined}>
              <FieldLabel htmlFor="trigger-mode">Permissões do agente</FieldLabel>
              <OptionSelect id="trigger-mode" options={PERMISSION_MODES} value={mode} onChange={setMode} />
            </Field>
          )}
          {!tool && (
            <ListenField
              id="trigger-listen"
              className="sm:col-span-2"
              listen={listen}
              mention={mention}
              onListen={setListen}
              onMention={setMention}
            />
          )}
          {!tool && (
            <ReviewField
              id="trigger-review"
              className="sm:col-span-2"
              mention={listen === "mention" ? mention : undefined}
              value={review}
              onChange={setReview}
            />
          )}
          {!tool && (
            <FixField
              id="trigger-fix"
              className="sm:col-span-2"
              github={provider === "github"}
              value={fix}
              onChange={setFix}
            />
          )}
          {!tool && (
            <PrintsField
              id="trigger-prints"
              className="sm:col-span-2"
              github={provider === "github"}
              value={prints}
              onChange={setPrints}
              audience={audience}
            />
          )}
          <div className="flex flex-col gap-5 sm:col-span-2">
            <WorkField
              id="trigger-work"
              work={work}
              onChange={setWork}
              pinned={pinned}
              teamId={teamId}
              lends
              fromEvent
              onChosen={(p) => {
                suggestRepo(p?.repoUrl)
                suggestBlueprint(blueprints.data?.find((b) => b.id === p?.blueprint && !b.blocked)?.id)
                suggestAgent(agents.find((a) => a.id === p?.agent && !a.blocked)?.id)
              }}
              detached={copy?.detached}
            >
              <InstructionsField
                id="trigger-instructions"
                tool={tool ?? undefined}
                value={work.instructions}
                onChange={(instructions) => setWork({ ...work, instructions })}
              />
            </WorkField>
          </div>
          {!tool && (
            <AllowedUsersField
              id="trigger-users"
              className="sm:col-span-2"
              provider={provider}
              commanding={commanding}
              value={users}
              onChange={setUsers}
            />
          )}
          <TeamField
            id="trigger-team"
            className="sm:col-span-2"
            help="O time vê o gatilho e as sandboxes dele, e os maintainers podem apagar."
            risk={
              account.robot
                ? "Neste time, eles também mudam as instruções e o agente: o que pedirem sai como autorizado por você."
                : "Neste time, eles também mudam as instruções e o agente: o que pedirem roda com a sua conta."
            }
            value={teamId}
            onChange={setTeamId}
          />
          <OwnVariablesField
            id="trigger-variables"
            className="sm:col-span-2"
            teamId={teamId}
            agent={taskAgentOf(agent, agents)}
            value={variables}
            onChange={setVariables}
          />
        </div>
        <FieldDescription>
          A sandbox é isolada e só acessa os domínios liberados; o MR ou PR nasce como rascunho e espera revisão. Ao
          criar, você recebe a URL e o {!tool && provider === "github" ? "secret" : "token"} para colar{" "}
          {tool === "custom" ? "na ferramenta" : `no webhook do ${sourceName(tool ?? provider)}`}.
        </FieldDescription>
        {copy && (
          <Field orientation="horizontal">
            <Checkbox id="trigger-live" checked={live} onCheckedChange={setLive} aria-describedby="trigger-live-help" />
            <FieldContent>
              <FieldLabel htmlFor="trigger-live">Criar já ligado</FieldLabel>
              <FieldDescription id="trigger-live-help">
                Um gatilho não tem pausa: a cópia atende assim que a URL e o{" "}
                {!tool && provider === "github" ? "secret" : "token"} dela estiverem na ferramenta. Marque para criar.
              </FieldDescription>
            </FieldContent>
          </Field>
        )}
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!valid || create.isPending}>
            Criar gatilho
          </Button>
          <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onCancel}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}
