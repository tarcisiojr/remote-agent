import { useId, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PlusIcon, Trash2Icon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { AccountField, RepoBlocked } from "@/features/connections/account-field"
import { RepoUrlInput } from "@/features/connections/repo-search"
import { useAccountChoice, useConnections } from "@/features/connections/use-connections"
import { BlueprintField, SizeField, TeamBudgetNote, useSizeChoice } from "@/features/sandboxes/creation-fields"
import { RunningLimitNote } from "@/features/sandboxes/running-limit"
import { ConfirmDeleteButton } from "@/features/settings/confirm-delete-button"
import { PERMISSION_MODES } from "@/features/settings/permission-modes"
import { TaskAgentField, taskAgentOf, usesPermissionMode, useTaskAgents } from "@/features/settings/task-agent-field"
import { TeamField } from "@/features/teams/team-field"
import { OwnVariablesField } from "@/features/variables/own-variables-field"
import { api, type Split, type SplitRequest } from "@/lib/api"
import { AUTO_BLUEPRINT } from "@/lib/blueprint-choice"
import { validChoice } from "@/lib/own-variables"
import { queryKeys } from "@/lib/query-keys"
import { repoName } from "@/lib/repo-rule"
import { validateRepoUrl } from "@/lib/repo-url"
import { runningLimit } from "@/lib/running-limit"
import { repoProvider, SCM } from "@/lib/scm"
import { SPLIT_FACTORY } from "@/lib/security"
import {
  draftOf,
  draftReady,
  emptyPart,
  MAX_GOAL,
  MAX_PART_TEXT,
  MIN_PARTS,
  requestOf,
  roomWarning,
  type Draft,
} from "./model"
import { useSplitAction, useSplitRoom } from "./use-splits"

/** Uma divisão que a pessoa escreve do zero. */
export function NewSplitForm({ onCreated, onCancel }: { onCreated: (id: string) => void; onCancel: () => void }) {
  const field = useId()
  const [repoUrl, setRepoUrl] = useState("")
  const [touched, setTouched] = useState(false)
  const [teamId, setTeamId] = useState("")
  const [blueprint, setBlueprint] = useState(AUTO_BLUEPRINT)
  const account = useAccountChoice(repoUrl.trim(), "", teamId, { unattended: true })
  const size = useSizeChoice(teamId)
  const repoError = validateRepoUrl(repoUrl.trim())
  const shownError = touched ? repoError : null
  const ready = repoUrl.trim() !== "" && !repoError && !account.undecided && !account.blocked && !account.missing
  return (
    <SplitForm
      heading="Dividir uma tarefa"
      intro="Cada parte ganha um agente, uma sandbox e um branch. Escreva partes que não dependam umas das outras: elas não se veem enquanto trabalham."
      submitLabel="Começar as partes"
      teamId={teamId}
      repoUrl={repoUrl.trim()}
      ready={ready}
      save={(req) =>
        api.createSplit({
          ...req,
          repoUrl: repoUrl.trim(),
          connectionId: account.picked,
          teamId: teamId || undefined,
          blueprint,
          size: size.requested,
        })
      }
      onSaved={(s) => onCreated(s.id)}
      place={
        <>
          <Field data-invalid={shownError ? true : undefined}>
            <FieldLabel htmlFor={`${field}-repo`}>Repositório</FieldLabel>
            <RepoUrlInput
              id={`${field}-repo`}
              placeholder="https://gitlab.com/grupo/projeto.git"
              value={repoUrl}
              onChange={setRepoUrl}
              teamId={teamId}
              onBlur={() => setTouched(true)}
              aria-invalid={shownError ? true : undefined}
            />
            {shownError ? (
              <FieldError>{shownError}</FieldError>
            ) : account.blocked ? (
              <RepoBlocked reason={account.blocked} />
            ) : account.missing ? (
              <FieldError>
                Conecte uma conta de código deste servidor em Configurações: as partes precisam publicar os branches.
              </FieldError>
            ) : (
              <FieldDescription>As partes se juntam pelos branches dele.</FieldDescription>
            )}
          </Field>
          <AccountField id={`${field}-account`} choice={account} />
        </>
      }
      environment={
        <>
          <BlueprintField id={`${field}-blueprint`} value={blueprint} onChange={setBlueprint} />
          <TeamField
            id={`${field}-team`}
            help="O time vê as sandboxes das partes, e os maintainers podem suspender e apagar. O terminal continua só seu."
            risk="Neste time, eles também retomam as sandboxes."
            value={teamId}
            onChange={setTeamId}
          />
          <TeamBudgetNote budget={size.budget} personal />
          <SizeField id={`${field}-size`} choice={size} />
        </>
      }
      other={
        <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onCancel}>
          Voltar sem criar
        </Button>
      }
    />
  )
}

/** A divisão que um agente propôs. A pessoa a muda como quiser, e só então ela começa. */
export function ProposalForm({ split, onDiscarded }: { split: Split; onDiscarded: () => void }) {
  const discard = useSplitAction("Não foi possível recusar", () => api.cancelSplit(split.id), onDiscarded)
  return (
    <SplitForm
      heading="Um agente propôs dividir esta tarefa"
      intro="Nada começou ainda. O texto abaixo é do agente: leia cada parte e mude o que quiser, porque é isso que os agentes vão receber, com a sua conta."
      submitLabel="Confirmar e começar"
      proposal={split}
      teamId={split.teamId ?? ""}
      repoUrl={split.repoUrl}
      ready
      save={(req) => api.confirmSplit(split.id, req)}
      place={
        <p className="text-sm wrap-anywhere text-muted-foreground">
          As partes trabalham em <span className="font-mono text-foreground">{repoName(split.repoUrl)}</span>, com a
          conta, o blueprint e o tamanho da sandbox de onde veio a proposta.
        </p>
      }
      other={
        <ConfirmDeleteButton
          label="Recusar a proposta"
          text="Recusar"
          icon={null}
          className=""
          disabled={discard.isPending}
          title="Recusar esta divisão?"
          description="Nenhuma parte começa. O agente que a propôs continua na sandbox dele."
          confirmLabel="Recusar proposta"
          onConfirm={() => discard.mutate()}
        />
      }
    />
  )
}

interface SplitFormProps {
  heading: string
  intro: string
  submitLabel: string
  proposal?: Split
  teamId: string
  repoUrl: string
  /** Se o que é só deste formulário está certo. */
  ready: boolean
  save: (req: SplitRequest) => Promise<Split>
  onSaved?: (split: Split) => void
  place: React.ReactNode
  environment?: React.ReactNode
  other: React.ReactNode
}

function SplitForm(props: SplitFormProps) {
  const { heading, proposal, teamId, repoUrl, submitLabel } = props
  const field = useId()
  const queryClient = useQueryClient()
  const [draft, setDraft] = useState<Draft>(() => draftOf(proposal))
  const set = (change: Partial<Draft>) => setDraft((d) => ({ ...d, ...change }))
  const agents = useTaskAgents()
  const asksMode = usesPermissionMode(draft.agent, agents)
  const scm = SCM[repoProvider(repoUrl, useConnections().data)]
  const policy = useQuery({
    queryKey: queryKeys.policyOf(teamId),
    queryFn: () => api.getPolicy(teamId),
    staleTime: 60_000,
  })
  const rules = policy.data?.split
  const max = rules?.maxParts.value ?? SPLIT_FACTORY.maxParts
  const off = rules?.enabled.value === false
  const start = useMutation({
    mutationFn: () => props.save(requestOf(draft, asksMode)),
    onSuccess: async (split) => {
      queryClient.setQueryData(queryKeys.split(split.id), split)
      props.onSaved?.(split)
      await queryClient.invalidateQueries({ queryKey: queryKeys.splits })
    },
  })
  const running = runningLimit(start.error)
  const full = roomWarning(useSplitRoom(draft.parts.length, draft.separate).data)
  const ready = props.ready && !off && draftReady(draft, max) && validChoice(draft.variables)
  const setPart = (id: number, change: Partial<Draft["parts"][number]>) =>
    set({ parts: draft.parts.map((p) => (p.id === id ? { ...p, ...change } : p)) })

  return (
    <form
      className="flex min-w-0 flex-col gap-6"
      onSubmit={(e) => {
        e.preventDefault()
        if (ready && !start.isPending) start.mutate()
      }}
    >
      <header className="flex flex-col gap-1">
        <h2 className="text-base font-semibold text-balance">{heading}</h2>
        <p className="max-w-prose text-sm text-pretty text-muted-foreground">{props.intro}</p>
      </header>
      {off && (
        <p role="alert" className="max-w-prose text-sm text-destructive">
          {rules.enabled.origin === "team" ? "O time" : "A organização"} não deixa dividir tarefas. Quem administra muda
          isso em Configurações, Segurança.
        </p>
      )}

      <FieldGroup className="max-w-2xl gap-4">
        <Field>
          <FieldLabel htmlFor={`${field}-title`}>Do que se trata</FieldLabel>
          <Input
            id={`${field}-title`}
            required
            maxLength={80}
            placeholder="Trocar o login por OAuth"
            value={draft.title}
            onChange={(e) => set({ title: e.target.value })}
          />
        </Field>
        {props.place}
        <Field>
          <FieldLabel htmlFor={`${field}-goal`}>O que vale para todas as partes</FieldLabel>
          <Textarea
            id={`${field}-goal`}
            rows={3}
            maxLength={MAX_GOAL}
            placeholder="O objetivo, o que já foi decidido e o que ninguém deve mudar"
            value={draft.goal}
            onChange={(e) => set({ goal: e.target.value })}
          />
          <FieldDescription>Opcional. Todos os agentes recebem este texto, também o da etapa final.</FieldDescription>
        </Field>
      </FieldGroup>

      <section aria-labelledby={`${field}-parts`} className="flex max-w-2xl flex-col gap-3">
        <h3 id={`${field}-parts`} className="text-sm font-semibold">
          Partes{" "}
          <span className="font-normal text-muted-foreground">
            {draft.parts.length} de até {max}
          </span>
        </h3>
        <ol className="flex flex-col divide-y divide-border border-y border-border">
          {draft.parts.map((p, i) => (
            <li key={p.id} className="flex flex-col gap-2 py-3">
              <div className="flex items-end gap-2">
                <Field className="gap-1.5">
                  <FieldLabel htmlFor={`${field}-part-${p.id}`}>Parte {i + 1}</FieldLabel>
                  <Input
                    id={`${field}-part-${p.id}`}
                    required
                    maxLength={80}
                    placeholder={i === 0 ? "API do login" : "Tela do login"}
                    value={p.title}
                    onChange={(e) => setPart(p.id, { title: e.target.value })}
                  />
                </Field>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  className="shrink-0 pointer-coarse:size-11"
                  aria-label={`Tirar a parte ${i + 1}`}
                  title={draft.parts.length <= MIN_PARTS ? "São ao menos duas partes" : `Tirar a parte ${i + 1}`}
                  disabled={draft.parts.length <= MIN_PARTS}
                  onClick={() => {
                    const rest = draft.parts.filter((other) => other.id !== p.id)
                    set({ parts: rest })
                    document.getElementById(`${field}-part-${rest[Math.min(i, rest.length - 1)].id}`)?.focus()
                  }}
                >
                  <Trash2Icon />
                </Button>
              </div>
              <Textarea
                aria-label={`O que o agente da parte ${i + 1} faz`}
                required
                rows={4}
                maxLength={MAX_PART_TEXT}
                placeholder="O que fazer, onde e como saber que terminou"
                value={p.text}
                onChange={(e) => setPart(p.id, { text: e.target.value })}
              />
            </li>
          ))}
        </ol>
        {draft.parts.length > max && (
          <FieldError>As regras de segurança deixam até {max} partes. Tire ou junte algumas.</FieldError>
        )}
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="self-start pointer-coarse:h-11"
          disabled={draft.parts.length >= max}
          onClick={() => set({ parts: [...draft.parts, emptyPart()] })}
        >
          <PlusIcon data-icon="inline-start" />
          Incluir parte
        </Button>
      </section>

      <FieldGroup className="max-w-2xl gap-4">
        <Field orientation="horizontal">
          <Checkbox
            id={`${field}-separate`}
            checked={draft.separate}
            onCheckedChange={(separate) => set({ separate })}
            aria-describedby={`${field}-separate-help`}
          />
          <FieldContent>
            <FieldLabel htmlFor={`${field}-separate`}>Um {scm.short} por parte</FieldLabel>
            <FieldDescription id={`${field}-separate-help`}>
              Desmarcado, outro agente junta os branches no fim, resolve os conflitos e abre um {scm.short} só.
            </FieldDescription>
          </FieldContent>
        </Field>
        <Field>
          <FieldLabel htmlFor={`${field}-base`}>Branch de onde partem</FieldLabel>
          <Input
            id={`${field}-base`}
            className="font-mono"
            placeholder="o padrão do repositório"
            value={draft.base}
            onChange={(e) => set({ base: e.target.value })}
          />
        </Field>
        {props.environment}
        <TaskAgentField
          id={`${field}-agent`}
          agents={agents}
          value={draft.agent}
          onChange={(agent) => set({ agent })}
          comments={false}
        />
        {asksMode && (
          <Field>
            <FieldLabel htmlFor={`${field}-mode`}>Permissões do agente</FieldLabel>
            <OptionSelect
              id={`${field}-mode`}
              options={PERMISSION_MODES}
              value={draft.permissionMode}
              onChange={(permissionMode) => set({ permissionMode })}
            />
          </Field>
        )}
        <OwnVariablesField
          id={`${field}-variables`}
          teamId={teamId}
          agent={taskAgentOf(draft.agent, agents)}
          value={draft.variables}
          onChange={(variables) => set({ variables })}
        />
      </FieldGroup>

      <div className="flex max-w-2xl flex-col gap-3 border-t border-border pt-4">
        <p className="text-sm text-pretty text-muted-foreground">
          Cada parte conta nos seus limites e no orçamento
          {rules && `, e até ${rules.parallel.value} trabalham ao mesmo tempo`}. As outras esperam a vez.
        </p>
        <p role="status" className="text-sm font-medium text-pretty empty:hidden">
          {full}
        </p>
        {running && <RunningLimitNote limit={running} pending={start.isPending} onFreed={() => start.mutate()} />}
        {start.error && !running && (
          <FieldError className="first-letter:uppercase">{start.error.message.replace(/\.$/, "")}.</FieldError>
        )}
        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready || start.isPending}>
            {start.isPending && <Spinner data-icon="inline-start" />}
            {submitLabel}
          </Button>
          {props.other}
        </div>
      </div>
    </form>
  )
}
