import { useId, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ChevronRightIcon, PlusIcon, UserMinusIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { useMe } from "@/features/auth/auth-gate"
import { api, type Organization, type Team, type TeamMember, type TeamRole } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { LoadError } from "./load-error"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"

const TEAM_ROLES: { value: TeamRole; label: string }[] = [
  { value: "member", label: "Membro" },
  { value: "maintainer", label: "Maintainer" },
]

/** Mudanças em times também mudam o que a própria pessoa pode fazer. */
function useRefreshTeams() {
  const queryClient = useQueryClient()
  return () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: queryKeys.teams }),
      queryClient.invalidateQueries({ queryKey: queryKeys.me }),
    ])
}

/** Times da organização: o administrador cuida de todos; os demais veem os seus. */
export function TeamsSection() {
  const me = useMe()
  const [creating, setCreating] = useState(false)
  const teams = useQuery({ queryKey: queryKeys.teams, queryFn: () => api.listTeams() })
  const organization = useQuery({ queryKey: queryKeys.organization, queryFn: () => api.getOrganization() })
  const creates = allows(me, "teams:create")
  const failed = teams.error ?? organization.error
  return (
    <SettingsSection
      id="teams"
      title="Times"
      description="Quem está num time vê as sandboxes, automações, blueprints e notas postas nele. O terminal continua só do dono, e a conta usada é sempre a dele."
    >
      {failed && (
        <LoadError
          what="os times"
          error={failed}
          onRetry={() => void Promise.all([teams.refetch(), organization.refetch()])}
        />
      )}
      {!failed && !(teams.data && organization.data) && <Skeleton className="h-24 w-full" />}
      {!failed && teams.data && organization.data && (
        <>
          <SettingsGroupBlock
            title={creates ? "Todos os times" : "Seus times"}
            action={
              creates &&
              !creating && (
                <Button size="sm" className="pointer-coarse:h-11" onClick={() => setCreating(true)}>
                  <PlusIcon data-icon="inline-start" />
                  Novo time
                </Button>
              )
            }
          >
            {creating && <NewTeamForm onClose={() => setCreating(false)} />}
            {teams.data.length === 0 && !creating && (
              <p className="max-w-[65ch] text-sm text-muted-foreground">
                {creates
                  ? "Nenhum time ainda. Crie um para as pessoas verem o trabalho umas das outras."
                  : "Você não está em nenhum time."}
              </p>
            )}
            {teams.data.length > 0 && (
              <ul className="flex flex-col divide-y divide-border border-y border-border">
                {teams.data.map((t) => (
                  <TeamRow key={t.id} team={t} organization={organization.data} />
                ))}
              </ul>
            )}
          </SettingsGroupBlock>
          {allows(me, "organization:manage") && <OrganizationBlock organization={organization.data} />}
        </>
      )}
    </SettingsSection>
  )
}

function NewTeamForm({ onClose }: { onClose: () => void }) {
  const refresh = useRefreshTeams()
  const [name, setName] = useState("")
  const create = useMutation({
    mutationFn: () => api.createTeam(name.trim()),
    onSuccess: async () => {
      await refresh()
      onClose()
    },
    onError: toastError("Não foi possível criar o time"),
  })
  return (
    <form
      className="flex max-w-xl flex-col gap-3 pb-2"
      aria-label="Novo time"
      onSubmit={(e) => {
        e.preventDefault()
        if (name.trim() && !create.isPending) create.mutate()
      }}
    >
      <Field>
        <FieldLabel htmlFor="team-name">Nome do time</FieldLabel>
        <Input
          id="team-name"
          autoFocus
          autoComplete="off"
          maxLength={60}
          placeholder="Pagamentos"
          className="pointer-coarse:h-11"
          value={name}
          onChange={(e) => setName(e.target.value)}
        />
      </Field>
      <div className="flex gap-2">
        <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!name.trim() || create.isPending}>
          {create.isPending && <Spinner data-icon="inline-start" />}
          Criar time
        </Button>
        <Button type="button" size="sm" variant="ghost" className="pointer-coarse:h-11" onClick={onClose}>
          Cancelar
        </Button>
      </div>
    </form>
  )
}

function TeamRow({ team, organization }: { team: Team; organization: Organization }) {
  const role = useMe().teams.find((t) => t.id === team.id)?.role
  return (
    <li>
      <Collapsible>
        <CollapsibleTrigger className="group flex w-full items-center gap-2 rounded-md py-2 text-left outline-none hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:min-h-11">
          <ChevronRightIcon
            aria-hidden
            className="size-4 shrink-0 text-muted-foreground transition-transform group-data-panel-open:rotate-90 motion-reduce:transition-none"
          />
          <span className="min-w-0 flex-1 truncate text-sm font-medium">{team.name}</span>
          <span className="shrink-0 pr-1 text-xs text-muted-foreground">
            {role && `${role === "maintainer" ? "você é maintainer" : "você é membro"} · `}
            {team.members === 1 ? "1 pessoa" : `${team.members} pessoas`}
          </span>
        </CollapsibleTrigger>
        <CollapsibleContent>
          <div className="flex flex-col gap-5 pt-1 pb-5 pl-6">
            <Members team={team} />
            {allows(team, "team:edit") && <TeamSettings key={team.name} team={team} organization={organization} />}
          </div>
        </CollapsibleContent>
      </Collapsible>
    </li>
  )
}

function Members({ team }: { team: Team }) {
  const manages = allows(team, "team:members")
  const members = useQuery({ queryKey: queryKeys.teamMembers(team.id), queryFn: () => api.listTeamMembers(team.id) })
  if (members.isError) {
    return <LoadError what="os membros" error={members.error} onRetry={() => void members.refetch()} />
  }
  if (members.isPending) {
    return <Skeleton className="h-16 w-full" />
  }
  return (
    <div className="flex flex-col gap-3">
      {members.data.length === 0 && (
        <p className="text-sm text-muted-foreground">Ninguém ainda. Inclua a primeira pessoa pelo e-mail.</p>
      )}
      {members.data.length > 0 && (
        <ul aria-label={`Membros de ${team.name}`} className="flex flex-col">
          {members.data.map((m) => (
            <MemberRow key={m.userId} team={team} member={m} manages={manages} />
          ))}
        </ul>
      )}
      {manages && <AddMemberForm team={team} />}
    </div>
  )
}

function MemberRow({ team, member, manages }: { team: Team; member: TeamMember; manages: boolean }) {
  const isMe = useMe().id === member.userId
  const refresh = useRefreshTeams()
  const name = member.name || member.email
  const roleId = useId()
  const change = useMutation({
    mutationFn: (role: TeamRole) => api.setTeamMember(team.id, member.userId, role),
    onSuccess: refresh,
    onError: toastError("Não foi possível mudar o papel"),
  })
  const remove = useMutation({
    mutationFn: () => api.removeTeamMember(team.id, member.userId),
    onSuccess: refresh,
    onError: toastError("Não foi possível tirar a pessoa do time"),
  })
  return (
    <li className="flex min-h-11 items-center gap-3 py-1">
      <div className="flex min-w-0 flex-1 flex-col">
        <span className="flex min-w-0 items-center gap-2 text-sm">
          <span className="truncate">{name}</span>
          {isMe && <span className="shrink-0 text-xs text-muted-foreground">você</span>}
        </span>
        <span className="truncate text-xs text-muted-foreground">{member.email}</span>
      </div>
      {manages ? (
        <>
          <div className="w-32 shrink-0">
            <label htmlFor={roleId} className="sr-only">
              Papel de {name} no time
            </label>
            <OptionSelect
              id={roleId}
              options={TEAM_ROLES}
              value={member.role}
              onChange={(role) => role !== member.role && change.mutate(role as TeamRole)}
            />
          </div>
          <ConfirmDeleteButton
            label={`Tirar ${name} do time`}
            title={isMe ? `Sair do time ${team.name}?` : `Tirar ${name} do time ${team.name}?`}
            description={
              isMe
                ? "Você deixa de ver o que é do time. O que é seu e estava nele volta a ser só seu."
                : "A pessoa deixa de ver o que é do time. O que é dela e estava nele volta a ser só dela."
            }
            confirmLabel={isMe ? "Sair do time" : "Tirar do time"}
            icon={<UserMinusIcon />}
            className=""
            disabled={change.isPending || remove.isPending}
            onConfirm={() => remove.mutate()}
          />
        </>
      ) : (
        <span className="shrink-0 text-xs text-muted-foreground">
          {TEAM_ROLES.find((r) => r.value === member.role)?.label}
        </span>
      )}
    </li>
  )
}

function AddMemberForm({ team }: { team: Team }) {
  const refresh = useRefreshTeams()
  const id = useId()
  const [email, setEmail] = useState("")
  const [role, setRole] = useState<TeamRole>("member")
  const add = useMutation({
    mutationFn: () => api.addTeamMember(team.id, email.trim(), role),
    onSuccess: async () => {
      setEmail("")
      await refresh()
    },
    onError: toastError("Não foi possível incluir a pessoa"),
  })
  const ready = email.includes("@") && !add.isPending
  return (
    <form
      className="flex max-w-xl flex-col gap-2"
      aria-label={`Incluir pessoa em ${team.name}`}
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) add.mutate()
      }}
    >
      <div className="flex flex-col gap-3 sm:flex-row sm:items-end">
        <Field className="min-w-0 flex-1">
          <FieldLabel htmlFor={`${id}-email`}>E-mail</FieldLabel>
          <Input
            id={`${id}-email`}
            type="email"
            autoComplete="off"
            autoCapitalize="none"
            className="pointer-coarse:h-11"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
        </Field>
        <Field className="sm:w-36">
          <FieldLabel htmlFor={`${id}-role`}>Papel no time</FieldLabel>
          <OptionSelect id={`${id}-role`} options={TEAM_ROLES} value={role} onChange={(v) => setRole(v as TeamRole)} />
        </Field>
        <Button
          type="submit"
          variant="outline"
          className="self-start sm:self-auto pointer-coarse:h-11"
          disabled={!ready}
        >
          {add.isPending && <Spinner data-icon="inline-start" />}
          Incluir
        </Button>
      </div>
      <p className="text-xs text-muted-foreground">
        A pessoa já precisa ter entrado na plataforma. Maintainers também cuidam dos membros.
      </p>
    </form>
  )
}

function TeamSettings({ team, organization }: { team: Team; organization: Organization }) {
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
      <MaintainersSwitch
        checked={allowed && team.policy.maintainersEdit}
        disabled={!allowed || save.isPending}
        help={
          allowed
            ? "Inclui as instruções de gatilhos e agendamentos, que rodam com a conta do dono."
            : "Desligado para toda a organização. O time só pode restringir."
        }
        onChange={(maintainersEdit) => save.mutate({ policy: { maintainersEdit } })}
      />
      <ConfirmDeleteButton
        label={`Apagar o time ${team.name}`}
        title={`Apagar o time ${team.name}?`}
        description="Nada do que é dele se perde: sandboxes, automações, blueprints e notas voltam a ser só dos donos."
        confirmLabel="Apagar time"
        text="Apagar o time"
        className="-ml-2.5 self-start"
        disabled={remove.isPending}
        onConfirm={() => remove.mutate()}
      />
    </div>
  )
}

function OrganizationBlock({ organization }: { organization: Organization }) {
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
      <MaintainersSwitch
        checked={organization.policy.maintainersEdit}
        disabled={save.isPending}
        help="Vale para todos os times; cada um pode desligar. Desligado aqui, só o dono altera o que é dele."
        onChange={(maintainersEdit) => save.mutate({ policy: { maintainersEdit } })}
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

function MaintainersSwitch({
  checked,
  disabled,
  help,
  onChange,
}: {
  checked: boolean
  disabled: boolean
  help: string
  onChange: (on: boolean) => void
}) {
  const id = useId()
  return (
    <Field orientation="horizontal" className="max-w-[65ch]">
      <FieldContent>
        <FieldLabel htmlFor={id}>Maintainers alteram e apagam o que é do time</FieldLabel>
        <FieldDescription>{help}</FieldDescription>
      </FieldContent>
      <Switch id={id} checked={checked} disabled={disabled} onCheckedChange={onChange} />
    </Field>
  )
}
