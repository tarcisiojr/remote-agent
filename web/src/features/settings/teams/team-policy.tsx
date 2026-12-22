import { useId, useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { api, type Organization, type Team } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { DuplicateButton } from "../duplicate/row-menu"
import { SettingsGroupBlock } from "../settings-section"
import { OrganizationAuthorship, TeamAuthorship } from "./authorship-options"
import { PolicySwitch } from "./policy-switch"
import { OrganizationRepos, TeamRepos } from "./level-repos"
import { TeamLimits } from "./team-limits"
import { useRefreshTeams } from "./use-refresh-teams"

const MAINTAINERS = "Maintainers agem no que é dos colegas de time"

/** Nome, regras e fim do time. */
export function TeamSettings({
  team,
  organization,
  onDuplicate,
}: {
  team: Team
  organization: Organization
  /** Só para quem cria times. */
  onDuplicate?: (from: HTMLElement) => void
}) {
  const refresh = useRefreshTeams()
  const remove = useMutation({
    mutationFn: () => api.deleteTeam(team.id),
    onSuccess: refresh,
    onError: toastError("Não foi possível apagar o time"),
  })
  const save = useMutation({
    mutationFn: (to: Partial<Pick<Team, "name" | "policy">>) =>
      api.updateTeam(team.id, { name: team.name, policy: team.policy, ...to }),
    onSuccess: refresh,
    onError: toastError("Não foi possível salvar o time"),
  })
  const allowed = organization.policy.maintainersEdit
  return (
    <div className="flex flex-col gap-4 border-t border-border pt-4">
      <RenameForm
        label="Nome do time"
        name={team.name}
        pending={save.isPending}
        onSave={(name) => save.mutate({ name })}
      />
      <PolicySwitch
        label={MAINTAINERS}
        checked={allowed && team.policy.maintainersEdit}
        disabled={!allowed || save.isPending}
        help={
          allowed
            ? "Desligado aqui, os maintainers deste time só suspendem e apagam o que é dos colegas."
            : "Desligado para toda a organização, e o time só pode restringir. Os maintainers suspendem e apagam."
        }
        onChange={(maintainersEdit) => save.mutate({ policy: { ...team.policy, maintainersEdit } })}
      />
      <PolicySwitch
        label="Webhooks levam o que é do time"
        checked={!team.policy.noWebhooks}
        disabled={save.isPending}
        help="Desligado aqui, o que é do time não sai pelos webhooks dele nem pelos pessoais. Os da organização continuam."
        onChange={(on) => save.mutate({ policy: { ...team.policy, noWebhooks: !on } })}
      />
      <TeamLimits
        limits={team.policy.limits}
        disabled={save.isPending}
        onChange={(limits) => save.mutate({ policy: { ...team.policy, limits } })}
      />
      <TeamRepos teamId={team.id} />
      <TeamAuthorship
        organization={organization.policy.authorship}
        team={team.policy.authorship}
        disabled={save.isPending}
        onChange={(authorship) => save.mutate({ policy: { ...team.policy, authorship } })}
      />
      <div className="-ml-2.5 flex flex-wrap gap-1">
        {onDuplicate && <DuplicateButton text name={`o time ${team.name}`} onDuplicate={onDuplicate} />}
        <ConfirmDeleteButton
          label={`Apagar o time ${team.name}`}
          title={`Apagar o time ${team.name}?`}
          description="Nada do que é dele se perde: sandboxes, automações, blueprints e notas voltam a ser só dos donos."
          confirmLabel="Apagar time"
          text="Apagar o time"
          className=""
          disabled={remove.isPending}
          onConfirm={() => remove.mutate()}
        />
      </div>
    </div>
  )
}

/** Nome da organização e a regra que vale para todos os times. */
export function OrganizationBlock({ organization }: { organization: Organization }) {
  const queryClient = useQueryClient()
  const save = useMutation({
    mutationFn: (to: Partial<Organization>) => api.setOrganization({ ...organization, ...to }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.organization }),
    onError: toastError("Não foi possível salvar a organização"),
  })
  return (
    <SettingsGroupBlock title="Organização">
      <RenameForm
        key={organization.name}
        label="Nome da organização"
        name={organization.name}
        pending={save.isPending}
        onSave={(name) => save.mutate({ name })}
      />
      <PolicySwitch
        label={MAINTAINERS}
        checked={organization.policy.maintainersEdit}
        disabled={save.isPending}
        help={
          "Ligado, os maintainers fazem os agentes agirem com a conta dos colegas: retomam sandboxes e mudam e executam " +
          "gatilhos e agendamentos. Também editam os blueprints do time, que executam scripts nas sandboxes de quem os " +
          "usa. Desligado, só suspendem e apagam. Cada time pode desligar."
        }
        onChange={(maintainersEdit) => save.mutate({ policy: { ...organization.policy, maintainersEdit } })}
      />
      <OrganizationRepos />
      <OrganizationAuthorship
        authorship={organization.policy.authorship}
        disabled={save.isPending}
        onChange={(authorship) => save.mutate({ policy: { ...organization.policy, authorship } })}
      />
    </SettingsGroupBlock>
  )
}

function RenameForm({
  label,
  name,
  pending,
  onSave,
}: {
  label: string
  name: string
  pending: boolean
  onSave: (name: string) => void
}) {
  const id = useId()
  const [text, setText] = useState(name)
  const changed = text.trim() !== "" && text.trim() !== name
  return (
    <form
      className="flex max-w-md items-end gap-2"
      onSubmit={(e) => {
        e.preventDefault()
        if (changed && !pending) onSave(text.trim())
      }}
    >
      <Field className="min-w-0 flex-1">
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        <Input
          id={id}
          autoComplete="off"
          maxLength={60}
          className="pointer-coarse:h-11"
          value={text}
          onChange={(e) => setText(e.target.value)}
        />
      </Field>
      <Button type="submit" variant="outline" className="pointer-coarse:h-11" disabled={!changed || pending}>
        Renomear
      </Button>
    </form>
  )
}
