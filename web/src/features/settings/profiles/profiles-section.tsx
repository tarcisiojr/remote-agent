import { useCallback, useState } from "react"
import { useQuery } from "@tanstack/react-query"

import { OptionSelect } from "@/components/option-select"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { useMe } from "@/features/auth/auth-gate"
import { useStoppedMcpLogins } from "@/features/connections/use-mcp-logins"
import { api, type McpAuthorization } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { LoadError } from "../load-error"
import { SettingsSection } from "../settings-section"
import { playbookCopy, skillCopy } from "../duplicate/drafts"
import { useDuplicate } from "../duplicate/use-duplicate"
import { InstructionsBlock } from "./instructions-block"
import { OrganizationProfilePolicy, TeamProfilePolicy } from "./profile-policy"
import { McpServersBlock } from "./mcp-servers-block"
import { OwnMcpLogins } from "./own-mcp-logins"
import { PlaybookEditor, type PlaybookDraft } from "./playbook-editor"
import { PlaybooksBlock } from "./playbooks-block"
import { PreviewBlock } from "./preview-block"
import { ReturnedMcpLogin } from "./returned-mcp-login"
import { SkillEditor, type SkillDraft } from "./skill-editor"
import { SkillsBlock } from "./skills-block"

const MINE = "me"
const ORGANIZATION = "organization"

const HELP: Record<string, string> = {
  [MINE]: "Só você vê. Vai para todas as suas sandboxes, inclusive as dos seus gatilhos e agendamentos.",
  [ORGANIZATION]: "Vai para as sandboxes de todas as pessoas.",
}
/** Quem deixou de operar agentes só apaga o que deixou. */
const LEFT_HELP = "Ficou de quando você usava agentes. Os servidores MCP e as suas conexões ainda podem ser desfeitos."
const TEAM_HELP = "Vai para as sandboxes criadas neste time, de qualquer pessoa dele."

/** Instruções e skills que os agentes recebem, de quem as escreveu até o texto pronto. */
export function ProfilesSection() {
  const me = useMe()
  const uses = allows(me, "agents:use")
  const [level, setLevel] = useState(uses ? MINE : ORGANIZATION)
  const [draft, setDraft] = useState<SkillDraft | null>(null)
  const copy = useDuplicate<SkillDraft>()
  const [playbook, setPlaybook] = useState<PlaybookDraft | null>(null)
  const playbookCopying = useDuplicate<PlaybookDraft>()
  const [returned, setReturned] = useState(false)
  const teams = useQuery({ queryKey: queryKeys.teams, queryFn: () => api.listTeams() })
  const left = useQuery({
    queryKey: queryKeys.mcpServers(MINE),
    queryFn: () => api.listMcpServers(MINE),
    enabled: !uses,
  })
  const connected = useQuery({ queryKey: queryKeys.mcpLogins, queryFn: () => api.listMcpLogins(), enabled: !uses })
  const mine = uses || level === MINE || (left.data?.items.length ?? 0) > 0 || (connected.data?.length ?? 0) > 0
  const stopped = useStoppedMcpLogins().length > 0
  const showServer = useCallback((of: McpAuthorization) => {
    setLevel(of.level === "person" ? MINE : of.level === "organization" ? ORGANIZATION : (of.teamId ?? MINE))
  }, [])
  const readable = (teams.data ?? []).filter((t) => allows(t, "team:profile"))
  const team = readable.find((t) => t.id === level)
  const profile = useQuery({ queryKey: queryKeys.profile(level), queryFn: () => api.getProfile(level) })

  if (draft && profile.data) {
    return (
      <SkillEditor
        level={level}
        draft={draft}
        skills={profile.data.skills}
        policy={profile.data.policy}
        onClose={() => {
          setDraft(null)
          setReturned(true)
        }}
      />
    )
  }
  if (playbook && profile.data) {
    return (
      <PlaybookEditor
        level={level}
        draft={playbook}
        playbooks={profile.data.playbooks}
        onClose={() => {
          setPlaybook(null)
          setReturned(true)
        }}
      />
    )
  }
  const options = [
    ...(mine ? [{ value: MINE, label: "Seu perfil" }] : []),
    ...readable.map((t) => ({ value: t.id, label: `Time ${t.name}` })),
    { value: ORGANIZATION, label: "Organização" },
  ]
  return (
    <>
      {copy.copying && profile.data && (
        <SkillEditor
          level={level}
          draft={copy.copying}
          skills={profile.data.skills}
          policy={profile.data.policy}
          onClose={copy.close}
        />
      )}
      {playbookCopying.copying && profile.data && (
        <PlaybookEditor
          level={level}
          draft={playbookCopying.copying}
          playbooks={profile.data.playbooks}
          onClose={playbookCopying.close}
        />
      )}
      <div hidden={!!copy.copying || !!playbookCopying.copying}>
        <SettingsSection
          id="profiles"
          title="Perfis e skills"
          description="O que todo agente deve saber antes de começar. As instruções entram em todas as sessões; uma skill é um passo a passo que o agente abre só quando a tarefa pede. Um perfil orienta o agente, mas não o impede de nada: para isso existem as permissões e a rede."
        >
          <ReturnedMcpLogin onServer={showServer} />
          {/* Uma conexão que espera a pessoa vem primeiro, em qualquer perfil: é aqui que o sino a traz. */}
          {stopped && <OwnMcpLogins />}
          <Field className="max-w-sm">
            <FieldLabel htmlFor="profile-level">Perfil</FieldLabel>
            {/* O botão que fechou o editor saiu da tela: o foco vem para cá junto com o campo. */}
            <OptionSelect id="profile-level" options={options} value={level} onChange={setLevel} autoFocus={returned} />
            <FieldDescription>{level === MINE && !uses ? LEFT_HELP : (HELP[level] ?? TEAM_HELP)}</FieldDescription>
          </Field>
          {teams.isError && <LoadError what="os times" error={teams.error} onRetry={() => void teams.refetch()} />}
          {profile.isPending && <Skeleton className="h-40 w-full" />}
          {profile.isError && (
            <LoadError what="o perfil" error={profile.error} onRetry={() => void profile.refetch()} />
          )}
          {profile.data && (
            <>
              {/* A chave descarta o que se escrevia ao trocar de perfil. */}
              <InstructionsBlock key={`instructions-${level}`} level={level} profile={profile.data} />
              <SkillsBlock
                key={`skills-${level}`}
                level={level}
                profile={profile.data}
                onEdit={setDraft}
                onDuplicate={(skill, from) =>
                  copy.start({ files: skillCopy(skill, profile.data.skills), copyOf: skill.name }, from)
                }
              />
              <PlaybooksBlock
                key={`playbooks-${level}`}
                profile={profile.data}
                onEdit={setPlaybook}
                onDuplicate={(p, from) =>
                  playbookCopying.start({ playbook: playbookCopy(p, profile.data.playbooks), copyOf: p.name }, from)
                }
              />
            </>
          )}
          <McpServersBlock key={`mcp-${level}`} level={level} />
          {level === MINE && !stopped && <OwnMcpLogins />}
          {uses && <PreviewBlock key={`preview-${level}`} initialTeam={team?.id ?? ""} />}
          {level === ORGANIZATION && allows(me, "organization:manage") && <OrganizationProfilePolicy />}
          {team && allows(team, "team:edit") && <TeamProfilePolicy key={`policy-${team.id}`} teamId={team.id} />}
        </SettingsSection>
      </div>
    </>
  )
}
