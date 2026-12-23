import { useId, useState } from "react"
import { useMutation } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { api, type Organization, type Team } from "@/lib/api"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { DuplicateButton } from "../duplicate/row-menu"
import { SettingsGroupBlock } from "../settings-section"
import { OrganizationAuthorship, TeamAuthorship } from "./authorship-options"
import { PolicySwitch } from "./policy-switch"
import { OrganizationRepos, TeamRepos } from "./level-repos"
import { OrganizationSharing, TeamSharing } from "./sharing-options"
import { TeamLimits } from "./team-limits"
import { useRefreshTeams } from "./use-refresh-teams"

const MAINTAINERS = "Maintainers agem no que é dos colegas de time"
const MOVERS = "Quem move cartões no quadro pode comandar o agente"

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
      api.updateTeam(team.id, { name: team.name, policy: team.policy, revision: team.revision, ...to }),
    // Também na recusa: quem perdeu a vez precisa ver as regras de agora.
    onSettled: refresh,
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
      <PolicySwitch
        label="O time usa contas de código próprias"
        checked={!!organization.policy.teamAccounts && !team.policy.noTeamAccounts}
        disabled={!organization.policy.teamAccounts || save.isPending}
        help={
          organization.policy.teamAccounts
            ? "Desligado aqui, as sandboxes que usam uma conta do time param de falar com o repositório até ele ligar de novo. Nada é apagado."
            : "Desligado para toda a organização, e o time só pode restringir."
        }
        onChange={(on) => save.mutate({ policy: { ...team.policy, noTeamAccounts: !on } })}
      />
      <PolicySwitch
        label={MOVERS}
        checked={!!organization.policy.boardMovers && !team.policy.noBoardMovers}
        disabled={!organization.policy.boardMovers || save.isPending}
        help={
          organization.policy.boardMovers
            ? "Desligado aqui, nos gatilhos do time só comanda quem o dono de cada gatilho liberou."
            : "A organização não deixa: só comanda quem o dono de cada gatilho liberou."
        }
        onChange={(on) => save.mutate({ policy: { ...team.policy, noBoardMovers: !on } })}
      />
      <TeamLimits
        limits={team.policy.limits}
        disabled={save.isPending}
        onChange={(limits) => save.mutate({ policy: { ...team.policy, limits } })}
      />
      <TeamSharing
        organization={organization.policy.sharing}
        team={team.policy.sharing}
        disabled={save.isPending}
        onChange={(sharing) => save.mutate({ policy: { ...team.policy, sharing } })}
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
          description="Sandboxes, automações, blueprints e notas voltam a ser só dos donos. As contas de código do time são apagadas, com os tokens, e as sandboxes que as usavam pedem outra. As variáveis do time também são apagadas, com os valores, e as sessões novas abrem sem elas."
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
  const refresh = useRefreshTeams()
  const save = useMutation({
    mutationFn: (to: Partial<Organization>) => api.setOrganization({ ...organization, ...to }),
    onSettled: refresh,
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
      <PolicySwitch
        label="Os times podem ter contas de código"
        checked={!!organization.policy.teamAccounts}
        disabled={save.isPending}
        help={
          "Ligado, quem cuida de um time cadastra uma conta de robô que os membros usam sem ver o token, até em " +
          "repositórios que eles não alcançam com a conta deles. Quem cadastra diz em quais. Cada time pode desligar."
        }
        onChange={(teamAccounts) => save.mutate({ policy: { ...organization.policy, teamAccounts } })}
      />
      {organization.policy.teamAccounts && (
        <PolicySwitch
          label="Uma conta de time pode alcançar todos os repositórios"
          checked={!!organization.policy.teamAccountsAnyRepo}
          disabled={save.isPending}
          help={
            "Desligado, cada conta de time tem uma lista de repositórios ou grupos, e as que estão em “todos” param até " +
            "alguém escolher."
          }
          onChange={(teamAccountsAnyRepo) => save.mutate({ policy: { ...organization.policy, teamAccountsAnyRepo } })}
        />
      )}
      <PolicySwitch
        label="As pessoas podem conectar contas de código com token pessoal"
        checked={!organization.policy.personalTokensOff}
        disabled={save.isPending}
        help={
          "Desligado, elas conectam só pelos servidores com aplicação cadastrada em Acesso, autorizando na página do " +
          "servidor. As contas que já usam token continuam, mas ele não pode mais ser trocado por outro. As contas de " +
          "time seguem com token."
        }
        onChange={(on) => save.mutate({ policy: { ...organization.policy, personalTokensOff: !on } })}
      />
      <OrganizationSharing
        sharing={organization.policy.sharing}
        disabled={save.isPending}
        onChange={(sharing) => save.mutate({ policy: { ...organization.policy, sharing } })}
      />
      <PolicySwitch
        label={MOVERS}
        checked={!!organization.policy.boardMovers}
        disabled={save.isPending}
        help={
          "Ligado, o dono de um gatilho pode aceitar comandos de qualquer pessoa que mova cartões no quadro que ele " +
          "acompanha, mesmo sem ela estar liberada nele. O agente age com a conta do dono. Cada time pode desligar."
        }
        onChange={(boardMovers) => save.mutate({ policy: { ...organization.policy, boardMovers } })}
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
