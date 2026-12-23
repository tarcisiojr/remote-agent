import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { CircleCheckIcon, CircleSlashIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { useShareTeams } from "@/features/teams/use-teams"
import { api, type ProfilePreview } from "@/lib/api"
import { levelLabel, skillStateLabel } from "@/lib/profiles"
import { queryKeys } from "@/lib/query-keys"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"

/** O Select mostra o valor vazio como campo por preencher. */
const NO_TEAM = "none"
const AUTO = "auto"

/** O texto e as skills que chegam ao agente, já compostos, com o que ficou de fora e por quê. */
export function PreviewBlock({ initialTeam }: { initialTeam: string }) {
  const teams = useShareTeams()
  const [team, setTeam] = useState(teams.some((t) => t.id === initialTeam) ? initialTeam : NO_TEAM)
  const [blueprint, setBlueprint] = useState(AUTO)
  const teamId = team === NO_TEAM ? "" : team
  const blueprintId = blueprint === AUTO ? "" : blueprint
  const blueprints = useQuery({ queryKey: queryKeys.blueprints, queryFn: () => api.listBlueprints() })
  const preview = useQuery({
    queryKey: queryKeys.profilePreview(teamId, blueprintId),
    queryFn: () => api.previewProfile(teamId, blueprintId),
  })
  return (
    <SettingsGroupBlock title="O que o agente vai receber">
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Numa sandbox nova sua. Se duas partes se contradisserem, o agente é orientado a seguir a de cima: organização,
        time e pessoa.
      </p>
      <FieldGroup className="max-w-xl sm:flex-row">
        {teams.length > 0 && (
          <Field>
            <FieldLabel htmlFor="preview-team">Time da sandbox</FieldLabel>
            <OptionSelect
              id="preview-team"
              options={[{ value: NO_TEAM, label: "Nenhum" }, ...teams.map((t) => ({ value: t.id, label: t.name }))]}
              value={team}
              onChange={setTeam}
            />
          </Field>
        )}
        <Field>
          <FieldLabel htmlFor="preview-blueprint">Blueprint</FieldLabel>
          <OptionSelect
            id="preview-blueprint"
            options={[
              { value: AUTO, label: "Automático" },
              ...(blueprints.data ?? []).map((b) => ({ value: b.id, label: b.name })),
            ]}
            value={blueprint}
            onChange={setBlueprint}
          />
        </Field>
      </FieldGroup>
      {preview.isPending && <Skeleton className="h-32 w-full" />}
      {preview.isError && <LoadError what="a prévia" error={preview.error} onRetry={() => void preview.refetch()} />}
      {preview.data && <Composed preview={preview.data} team={teams.find((t) => t.id === teamId)?.name} />}
    </SettingsGroupBlock>
  )
}

function Composed({ preview, team }: { preview: ProfilePreview; team?: string }) {
  const { instructions, skills, mcpServers } = preview
  return (
    <>
      {instructions.length + skills.length + mcpServers.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          Nenhum perfil vale aqui: o agente recebe só o texto da plataforma e do blueprint.
        </p>
      ) : (
        <ul className="flex flex-col divide-y divide-border border-y border-border" aria-label="Partes do perfil">
          {instructions.map((i) => (
            <Part key={i.id} name="Instruções" origin={levelLabel(i.level, team)} />
          ))}
          {skills.map((s) => (
            <Part
              key={s.id}
              name={s.name}
              skill
              origin={levelLabel(s.level, team)}
              reason={skillStateLabel(s, skills, team)}
            />
          ))}
          {mcpServers.map((s) => (
            <Part
              key={s.id}
              name={s.name}
              skill
              note="servidor MCP"
              reason={s.blocked && "servidor MCP com o destino bloqueado pela rede"}
              origin={levelLabel(s.level, team)}
            />
          ))}
        </ul>
      )}
      <pre
        tabIndex={0}
        aria-label="Texto que o agente recebe"
        className="max-h-96 overflow-auto rounded-md bg-muted/50 px-3 py-2 font-mono text-xs leading-5 break-words whitespace-pre-wrap outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
      >
        {preview.context}
      </pre>
    </>
  )
}

/** Uma parte do perfil: chega ao agente, ou fica de fora por um motivo. */
function Part({
  name,
  skill,
  origin,
  reason,
  note = "vai para o agente",
}: {
  name: string
  skill?: boolean
  origin: string
  reason?: string
  note?: string
}) {
  const Icon = reason ? CircleSlashIcon : CircleCheckIcon
  return (
    <li className="flex min-h-8 items-start gap-2 py-1.5 text-sm">
      <Icon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
      <span className="flex min-w-0 flex-1 flex-wrap gap-x-2">
        <span className={skill ? "font-mono break-all" : undefined}>{name}</span>
        <span className="text-muted-foreground">{reason || note}</span>
      </span>
      <span className="shrink-0 text-xs leading-5 text-muted-foreground">{origin}</span>
    </li>
  )
}
