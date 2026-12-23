import { useState } from "react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { ChevronRightIcon, PlusIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { useMe } from "@/features/auth/auth-gate"
import { api, type Organization, type Team } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { copyName } from "@/lib/copy-name"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { DuplicateForm } from "./duplicate/duplicate-form"
import { useDuplicate } from "./duplicate/use-duplicate"
import { LoadError } from "./load-error"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"
import { copyTeam } from "./teams/copy-team"
import type { UsageLinks } from "./connections/usage-details"
import { TeamAccounts } from "./teams/team-accounts"
import { TeamNetwork } from "./teams/team-network"
import { TeamVariables } from "./teams/team-variables"
import { TeamMembers } from "./teams/team-members"
import { OrganizationBlock, TeamSettings } from "./teams/team-policy"
import { useRefreshTeams } from "./teams/use-refresh-teams"

/** Times da organização: o administrador cuida de todos; os demais veem os seus. */
export function TeamsSection(links: UsageLinks) {
  const me = useMe()
  const [creating, setCreating] = useState(false)
  const teams = useQuery({ queryKey: queryKeys.teams, queryFn: () => api.listTeams() })
  const organization = useQuery({ queryKey: queryKeys.organization, queryFn: () => api.getOrganization() })
  const copy = useDuplicate<{ team: Team; name: string }>()
  const creates = allows(me, "teams:create")
  const failed = teams.error ?? organization.error
  return (
    <SettingsSection
      id="teams"
      title="Times"
      description="Quem está num time vê as sandboxes, automações, blueprints e notas postas nele. Só o dono abre o terminal ou convida alguém para vê-lo, e o agente trabalha com a conta de código dele ou com a do time."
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
              !creating &&
              !copy.copying && (
                <Button size="sm" className="pointer-coarse:h-11" onClick={() => setCreating(true)}>
                  <PlusIcon data-icon="inline-start" />
                  Novo time
                </Button>
              )
            }
          >
            {creating && <NewTeamForm onClose={() => setCreating(false)} />}
            {copy.copying && (
              <DuplicateForm
                key={copy.copying.team.id}
                from={copy.copying.team.name}
                note="Vêm as regras, os limites e os repositórios liberados. Ficam de fora as pessoas e tudo que é do time."
                focus="team-name"
                onCancel={copy.close}
              >
                <NewTeamForm copy={copy.copying} onClose={copy.close} />
              </DuplicateForm>
            )}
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
                  <TeamRow
                    key={t.id}
                    team={t}
                    organization={organization.data}
                    links={links}
                    onDuplicate={
                      creates
                        ? (from) => {
                            setCreating(false)
                            const taken = teams.data.map((o) => o.name)
                            copy.start({ team: t, name: copyName(t.name, taken, 60) }, from)
                          }
                        : undefined
                    }
                  />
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

function NewTeamForm({ copy, onClose }: { copy?: { team: Team; name: string }; onClose: () => void }) {
  const refresh = useRefreshTeams()
  const [name, setName] = useState(copy?.name ?? "")
  const create = useMutation({
    mutationFn: () => (copy ? copyTeam(copy.team, name.trim()) : api.createTeam(name.trim())),
    onSuccess: async () => {
      await refresh()
      onClose()
    },
    onError: async (err) => {
      toastError(copy ? "Não foi possível duplicar o time" : "Não foi possível criar o time")(err)
      // A cópia pode ter parado no meio, com o time já criado.
      if (copy) await refresh()
    },
  })
  return (
    <form
      className="flex max-w-xl flex-col gap-3 pb-2"
      aria-label={copy ? `Duplicar ${copy.team.name}` : "Novo time"}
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

function TeamRow({
  team,
  organization,
  links,
  onDuplicate,
}: {
  team: Team
  organization: Organization
  links: UsageLinks
  onDuplicate?: (from: HTMLElement) => void
}) {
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
            <TeamMembers team={team} />
            {allows(team, "team:accounts") && <TeamAccounts team={team} links={links} />}
            {allows(team, "team:variables") && <TeamVariables team={team} />}
            {allows(team, "team:network") && <TeamNetwork team={team} />}
            {allows(team, "team:edit") && (
              <TeamSettings key={team.name} team={team} organization={organization} onDuplicate={onDuplicate} />
            )}
          </div>
        </CollapsibleContent>
      </Collapsible>
    </li>
  )
}
