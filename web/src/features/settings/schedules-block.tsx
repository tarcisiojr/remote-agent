import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PencilIcon, PlayIcon, PlusIcon, TriangleAlertIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { AccountField, RepoBlocked } from "@/features/connections/account-field"
import { RepoUrlInput } from "@/features/connections/repo-search"
import { useAccountChoice } from "@/features/connections/use-connections"
import { useSuggestion } from "@/features/playbooks/use-suggestion"
import { usePinnedSummary, useWork, WorkField } from "@/features/playbooks/work-field"
import { TeamField } from "@/features/teams/team-field"
import { useOrigin } from "@/features/teams/use-teams"
import { OwnVariablesField } from "@/features/variables/own-variables-field"
import { api, type Playbook, type Schedule, type ScheduleInput } from "@/lib/api"
import { AUTO_BLUEPRINT, blueprintItems } from "@/lib/blueprint-choice"
import { NO_VARIABLES, sameChoice, validChoice, variablesSummary } from "@/lib/own-variables"
import { allows } from "@/lib/permissions"
import { incomplete, workOf } from "@/lib/playbooks"
import { formatRelative } from "@/lib/session-status"
import { validateRepoUrl } from "@/lib/repo-url"
import { ActsAs } from "./automation/commanding"
import { ConfirmDialog } from "./confirm-delete-button"
import { detachWork, scheduleCopy } from "./duplicate/drafts"
import { DuplicateForm } from "./duplicate/duplicate-form"
import { RowMenu } from "./duplicate/row-menu"
import { useCopyContext, useDuplicate } from "./duplicate/use-duplicate"
import { LoadError } from "./load-error"
import { PERMISSION_MODES } from "./permission-modes"
import { Choice, RecurrenceFields } from "./recurrence-fields"
import { describeCron, formatNextRun, fromCron, toCron } from "./schedule"
import { SettingsGroupBlock } from "./settings-section"
import { Stopped } from "./stopped"
import { TaskAgentField, taskAgentName, taskAgentOf, usesPermissionMode, useTaskAgents } from "./task-agent-field"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Só o que a pessoa escolhe, sem o que o servidor calcula. */
function toInput(s: Schedule): ScheduleInput {
  const { name, repoUrl, blueprint, agent, permissionMode, instructions, cron, timeZone, paused } = s
  return {
    name,
    repoUrl,
    blueprint,
    agent: agent ?? "",
    permissionMode,
    instructions,
    cron,
    timeZone,
    paused,
    teamId: s.teamId ?? "",
  }
}

interface ScheduleCopy {
  from: string
  draft: ScheduleInput
  detached?: string
  teamAccount?: string
  /** O conteúdo do playbook que a cópia traz. */
  playbookContent?: Playbook
}

/** Tarefas que o agente executa de tempos em tempos. */
export function SchedulesBlock() {
  const [editing, setEditing] = useState<Schedule | "new" | null>(null)
  const copy = useDuplicate<ScheduleCopy & { id: string }>()
  const context = useCopyContext()
  const list = useQuery({ queryKey: queryKeys.schedules, queryFn: () => api.listSchedules(), refetchInterval: 5000 })
  return (
    <SettingsGroupBlock
      title="Tarefas agendadas"
      action={
        !editing &&
        !copy.copying && (
          <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setEditing("new")}>
            <PlusIcon data-icon="inline-start" />
            Agendar tarefa
          </Button>
        )
      }
    >
      {editing && (
        <ScheduleForm
          key={editing === "new" ? "new" : editing.id}
          schedule={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
        />
      )}
      {copy.copying && (
        <DuplicateForm
          key={copy.copying.id}
          from={copy.copying.from}
          note="A cópia nasce pausada: ligue-a na lista quando quiser que comece."
          focus="schedule-name"
          onCancel={copy.close}
        >
          <ScheduleForm schedule={null} copy={copy.copying} onClose={copy.close} />
        </DuplicateForm>
      )}
      {list.isPending && <Skeleton className="h-8 w-full" />}
      {list.isError && <LoadError what="as tarefas agendadas" error={list.error} onRetry={() => void list.refetch()} />}
      {list.data?.length === 0 && !editing && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Nenhuma tarefa agendada. Use para o que se repete, como atualizar dependências ou revisar issues paradas.
        </p>
      )}
      {!!list.data?.length && (
        <ul className="divide-y border-y">
          {list.data.map((s) => (
            <ScheduleRow
              key={s.id}
              schedule={s}
              onEdit={() => {
                copy.leave()
                setEditing(s)
              }}
              onDuplicate={async (from) => {
                setEditing(null)
                const work = await detachWork(
                  scheduleCopy(s, list.data, context),
                  { instructions: s.instructions, content: s.playbookContent },
                  api.renderPlaybook
                )
                copy.start(
                  {
                    id: s.id,
                    from: s.name,
                    ...work,
                    teamAccount: s.teamAccount,
                    playbookContent: s.playbookContent,
                  },
                  from
                )
              }}
            />
          ))}
        </ul>
      )}
    </SettingsGroupBlock>
  )
}

function ScheduleRow({
  schedule: s,
  onEdit,
  onDuplicate,
}: {
  schedule: Schedule
  onEdit: () => void
  onDuplicate: (from: HTMLElement | null) => void
}) {
  const queryClient = useQueryClient()
  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.schedules })
  const run = useMutation({
    mutationFn: () => api.runSchedule(s.id),
    onSuccess: async () => {
      await refresh()
      toast.success("Execução iniciada", { description: "Acompanhe em Tarefas, logo abaixo." })
    },
    onError: toastError("Não foi possível executar"),
  })
  const toggle = useMutation({
    mutationFn: (paused: boolean) => api.saveSchedule(s.id, { ...toInput(s), paused }),
    onSuccess: refresh,
    onError: toastError("Não foi possível mudar a tarefa"),
  })
  const remove = useMutation({
    mutationFn: () => api.deleteSchedule(s.id),
    onSuccess: refresh,
    onError: toastError("Não foi possível remover a tarefa"),
  })
  const agents = useTaskAgents()
  const playbook = usePinnedSummary(s.playbook, s.playbookContent)
  const now = new Date()
  const origin = useOrigin()(s)
  const edits = allows(s, "trigger:edit")
  const chooses = edits && allows(s, "trigger:variables")
  return (
    <li className="flex flex-col gap-2 py-3 sm:flex-row sm:items-center sm:gap-4">
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <p className="truncate text-sm font-medium">{s.name}</p>
        <p className="text-xs text-muted-foreground">
          {describeCron(s.cron)} ({s.timeZone}) ·{" "}
          {s.nextRunAt ? `próxima ${formatNextRun(new Date(s.nextRunAt), now)}` : "pausada"}
          {s.agent && ` · ${taskAgentName(s.agent, agents)}`}
        </p>
        {playbook && <p className="truncate text-xs text-muted-foreground">{playbook}</p>}
        {origin && <p className="truncate text-xs text-muted-foreground first-letter:uppercase">{origin}</p>}
        {s.repoUrl && (
          <p className="truncate font-mono text-xs text-muted-foreground" title={s.repoUrl}>
            {s.repoUrl.replace(/^https:\/\//, "")}
          </p>
        )}
        <ActsAs username={s.teamAccount} />
        <Stopped reason={s.blocked} />
        {chooses && s.variables?.unreviewed ? (
          <Button
            variant="ghost"
            size="sm"
            className="-ml-2 max-w-full justify-start self-start px-2 font-normal text-muted-foreground pointer-coarse:h-11"
            aria-label={`${variablesSummary(s)}: revisar as variáveis de ${s.name}`}
            onClick={onEdit}
          >
            <TriangleAlertIcon data-icon="inline-start" className="text-warning" />
            <span className="truncate">
              {variablesSummary(s)}
              <span className="text-foreground"> · Revisar</span>
            </span>
          </Button>
        ) : (
          <p className="text-xs text-muted-foreground">{variablesSummary(s)}</p>
        )}
        {s.lastEventAt && (
          <p className="text-xs text-muted-foreground">
            Última {formatRelative(new Date(s.lastEventAt), now)}: {s.lastEvent}
          </p>
        )}
      </div>
      <div className="flex shrink-0 items-center gap-1">
        <Switch
          className="mr-2"
          aria-label={`Tarefa ${s.name} ativa`}
          checked={!s.paused}
          disabled={!edits || toggle.isPending}
          onCheckedChange={(active) => toggle.mutate(!active)}
        />
        {allows(s, "trigger:run") && (
          <Button
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={`Executar ${s.name} agora`}
            disabled={run.isPending}
            onClick={() => run.mutate()}
          >
            <PlayIcon data-icon="inline-start" />
            Executar agora
          </Button>
        )}
        {edits && (
          <Button
            variant="ghost"
            size="icon-sm"
            className="pointer-coarse:size-11"
            aria-label={`Editar ${s.name}`}
            title={`Editar ${s.name}`}
            onClick={onEdit}
          >
            <PencilIcon />
          </Button>
        )}
        <RowMenu
          name={s.name}
          removeLabel="Remover"
          removeDisabled={remove.isPending}
          onDuplicate={onDuplicate}
          remove={
            allows(s, "trigger:delete")
              ? (open, setOpen) => (
                  <ConfirmDialog
                    open={open}
                    onOpenChange={setOpen}
                    title="Remover a tarefa agendada?"
                    description="Ela deixa de ser executada e sai da lista de tarefas. A sandbox que ela usa continua aberta, com os arquivos."
                    confirmLabel="Remover"
                    onConfirm={() => remove.mutate()}
                  />
                )
              : undefined
          }
        />
      </div>
    </li>
  )
}

function ScheduleForm({
  schedule,
  copy,
  onClose,
}: {
  schedule: Schedule | null
  copy?: ScheduleCopy
  onClose: () => void
}) {
  const source = schedule ?? copy?.draft
  const queryClient = useQueryClient()
  const blueprints = useQuery({ queryKey: queryKeys.blueprints, queryFn: () => api.listBlueprints() })
  const agents = useTaskAgents()
  const [draft, setDraft] = useState<ScheduleInput>(() =>
    schedule
      ? { ...toInput(schedule), playbook: undefined, ...workOf(schedule) }
      : (copy?.draft ?? {
          name: "",
          repoUrl: "",
          blueprint: AUTO_BLUEPRINT,
          agent: "",
          permissionMode: "bypassPermissions",
          instructions: "",
          cron: "",
          timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone,
          paused: false,
          teamId: "",
        })
  )
  const [recurrence, setRecurrence] = useState(() => fromCron(source?.cron ?? "0 9 * * 1-5"))
  // O que roda com a conta do dono só ele troca.
  const lends = !schedule || allows(schedule, "trigger:lend")
  const chooses = !schedule || allows(schedule, "trigger:variables")
  const saved = schedule?.variables ?? NO_VARIABLES
  const [variables, setVariables] = useState(saved)
  const set = (change: Partial<ScheduleInput>) => setDraft((d) => ({ ...d, ...change }))
  const { blueprint } = draft
  const repoUrl = draft.repoUrl.trim()
  const repoError = validateRepoUrl(repoUrl)
  const sameRepo = source?.repoUrl === repoUrl
  // Outro repositório pede a escolha de novo, como na plataforma. A conta do time
  // não sai sem a pessoa escolher outra: trocada em silêncio, seria a dela.
  const account = useAccountChoice(
    lends ? repoUrl : "",
    sameRepo || schedule?.teamAccount ? source?.connectionId : "",
    draft.teamId,
    { unattended: true, existing: !!schedule, prefer: sameRepo ? copy?.teamAccount : "" }
  )
  // O que já existe e está parado ainda dá para pausar e editar; mudar para um repositório não liberado, não.
  const kept = schedule?.repoUrl === repoUrl && (schedule.teamId ?? "") === draft.teamId && !account.picked
  const blocked = lends && !kept ? account.blocked : ""
  const { frequency } = recurrence
  const pinnedContent = schedule?.playbookContent ?? copy?.playbookContent
  const pinned = source?.playbook && pinnedContent && { choice: source.playbook, content: pinnedContent }
  const { content } = useWork(draft, pinned)
  const suggestRepo = useSuggestion(draft.repoUrl, "", (repoUrl) => set({ repoUrl }))
  const suggestBlueprint = useSuggestion(blueprint, AUTO_BLUEPRINT, (blueprint) => set({ blueprint }))
  const suggestAgent = useSuggestion(draft.agent ?? "", "", (agent) => set({ agent }))
  const cron = toCron(recurrence)
  const valid =
    !!draft.name.trim() &&
    !incomplete(draft, content, true) &&
    !repoError &&
    !account.undecided &&
    (kept || !account.gone || !!account.picked) &&
    !blocked &&
    !!cron &&
    validChoice(variables) &&
    !!recurrence.time
  const save = useMutation({
    mutationFn: () => {
      // Quem edita só envia a conta que trocou. A cópia envia também a que trouxe, e
      // quem troca o time, a que segue escolhida na tela: ela não vai sozinha.
      const stays = !!schedule && schedule.connectionId === account.selected && (schedule.teamId ?? "") !== draft.teamId
      const connectionId = account.picked ?? (((copy || stays) && account.selected) || undefined)
      return api.saveSchedule(schedule?.id ?? null, {
        ...draft,
        repoUrl,
        connectionId,
        cron,
        variables: chooses && !(schedule && sameChoice(variables, saved)) ? variables : undefined,
      })
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.schedules })
      toast.success(schedule ? "Tarefa alterada" : copy ? "Tarefa criada, pausada" : "Tarefa agendada")
      onClose()
    },
    onError: toastError("Não foi possível salvar a tarefa"),
  })
  return (
    <form
      className="max-w-xl"
      aria-label={schedule ? `Editar ${schedule.name}` : copy ? `Duplicar ${copy.from}` : "Agendar tarefa"}
      onSubmit={(e) => {
        e.preventDefault()
        if (valid) save.mutate()
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="schedule-name">Nome</FieldLabel>
          <Input
            id="schedule-name"
            maxLength={80}
            placeholder="Atualizar dependências"
            value={draft.name}
            onChange={(e) => set({ name: e.target.value })}
          />
        </Field>
        <WorkField
          id="schedule"
          work={draft}
          onChange={({ instructions, playbook }) => set({ instructions, playbook })}
          pinned={pinned}
          teamId={draft.teamId}
          lends={lends}
          onChosen={(p) => {
            if (schedule) return // o que já roda não muda de ambiente por causa do texto
            suggestRepo(p?.repoUrl)
            suggestBlueprint(blueprints.data?.find((b) => b.id === p?.blueprint && !b.blocked)?.id)
            suggestAgent(agents.find((a) => a.id === p?.agent && !a.blocked)?.id)
          }}
          detached={copy?.detached}
        >
          <Field>
            <FieldLabel htmlFor="schedule-instructions">O que o agente deve fazer</FieldLabel>
            <Textarea
              id="schedule-instructions"
              className="max-h-80 min-h-24"
              maxLength={3000}
              placeholder="Ex.: atualize as dependências com correções de segurança, rode os testes e abra um MR."
              value={draft.instructions}
              onChange={(e) => set({ instructions: e.target.value })}
            />
          </Field>
        </WorkField>
        <FieldDescription>
          {usesPermissionMode(draft.agent, agents)
            ? "As execuções continuam a mesma conversa, na mesma sandbox: o agente lembra o que já fez."
            : "As execuções usam a mesma sandbox; cada uma começa uma conversa nova."}
        </FieldDescription>
        <div className="grid gap-4 sm:grid-cols-2">
          <RecurrenceFields id="schedule" value={recurrence} onChange={setRecurrence} />
          <FieldDescription className="sm:col-span-2">
            {frequency === "custom" &&
              "Minuto, hora, dia do mês, mês e dia da semana; no mínimo 15 minutos entre as execuções. "}
            No fuso {draft.timeZone}. Se a execução anterior ainda estiver em andamento, esta é pulada.
          </FieldDescription>
        </div>
        {lends && (
          <Field data-invalid={repoError ? true : undefined}>
            <FieldLabel htmlFor="schedule-repo">Repositório (opcional)</FieldLabel>
            <RepoUrlInput
              id="schedule-repo"
              placeholder="https://github.com/grupo/projeto"
              value={draft.repoUrl}
              onChange={(url) => set({ repoUrl: url })}
              teamId={draft.teamId}
              aria-invalid={repoError ? true : undefined}
            />
            {repoError && <FieldError>{repoError}</FieldError>}
            <RepoBlocked reason={account.blocked} />
            {account.missing && (
              <FieldDescription>
                Nenhuma conta de código conectada neste servidor. O agente precisa de uma para enviar o código.
              </FieldDescription>
            )}
          </Field>
        )}
        {lends && <AccountField id="schedule-account" choice={account} credit="O MR ou PR diz que você autorizou." />}
        <div className="grid gap-4 sm:grid-cols-2">
          {lends && (
            <Choice
              id="schedule-blueprint"
              label="Blueprint"
              items={blueprintItems(blueprints.data)}
              value={blueprint}
              onChange={(v) => set({ blueprint: v })}
            />
          )}
          <TaskAgentField
            id="schedule-agent"
            comments={false}
            agents={agents}
            value={draft.agent}
            onChange={(agent) => set({ agent })}
          />
          {lends && usesPermissionMode(draft.agent, agents) && (
            <Choice
              id="schedule-mode"
              label="Permissões do agente"
              items={PERMISSION_MODES}
              value={draft.permissionMode}
              onChange={(permissionMode) => set({ permissionMode })}
            />
          )}
        </div>
        {lends && (
          <TeamField
            id="schedule-team"
            help="O time vê a tarefa e a sandbox dela, e os maintainers podem apagar."
            risk={
              account.robot
                ? "Neste time, eles também mudam as instruções e executam: o que pedirem sai como autorizado por você."
                : "Neste time, eles também mudam as instruções e executam: o que pedirem roda com a sua conta."
            }
            value={draft.teamId}
            onChange={(teamId) => set({ teamId })}
          />
        )}
        {chooses && (
          <OwnVariablesField
            id="schedule-variables"
            teamId={draft.teamId}
            agent={taskAgentOf(draft.agent, agents)}
            existing={schedule ? "schedule" : undefined}
            value={variables}
            onChange={setVariables}
          />
        )}
        {schedule && (
          <FieldDescription>
            {lends
              ? "Trocar o repositório ou o blueprint começa outra sandbox e outra conversa na próxima execução."
              : `Repositório, blueprint e permissões do agente só ${schedule.ownerName || "o dono"} troca: a tarefa roda ${schedule.teamAccount ? "com a autorização" : "com a conta"} dessa pessoa.`}
          </FieldDescription>
        )}
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!valid || save.isPending}>
            {schedule ? "Salvar" : copy ? "Criar pausada" : "Agendar"}
          </Button>
          <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onClose}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}
