import { useRef, useState } from "react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { ChevronRightIcon, FileUpIcon, PlusIcon } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { useMe } from "@/features/auth/auth-gate"
import { api, type ComposedSkill, type Profile, type ProfileItem } from "@/lib/api"
import { allows } from "@/lib/permissions"
import { formatSize, savedBy, SKILL_EXAMPLE, SKILL_FILE, skillStateLabel } from "@/lib/profiles"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"
import { DuplicateButton } from "../duplicate/row-menu"
import { FileViewer } from "./file-viewer"
import { HelpSwitch } from "./help-switch"
import { ItemHistory } from "./item-history"
import type { SkillDraft } from "./skill-editor"
import { useRefreshProfiles } from "./use-refresh-profiles"

interface SkillsBlockProps {
  level: string
  profile: Profile
  onEdit: (draft: SkillDraft) => void
  onDuplicate: (skill: ProfileItem, from: HTMLElement) => void
}

/** As skills de um perfil: criar, importar, ler e escolher quais valem. */
export function SkillsBlock({ level, profile, onEdit, onDuplicate }: SkillsBlockProps) {
  const me = useMe()
  // A composição de quem olha diz quais das skills não chegam ao agente dele.
  const teamId = profile.teamId ?? ""
  const composes = allows(me, "agents:use") && (!teamId || me.teams.some((t) => t.id === teamId))
  const preview = useQuery({
    queryKey: queryKeys.profilePreview(teamId, ""),
    queryFn: () => api.previewProfile(teamId, ""),
    enabled: composes,
  })
  const composed = preview.data?.skills ?? []
  const { skills, canEdit, policy } = profile
  return (
    <SettingsGroupBlock
      title="Skills"
      action={
        canEdit && (
          <div className="flex gap-2">
            <ImportButton level={level} onEdit={onEdit} />
            <Button
              size="sm"
              className="pointer-coarse:h-11"
              onClick={() => onEdit({ files: { [SKILL_FILE]: SKILL_EXAMPLE } })}
            >
              <PlusIcon data-icon="inline-start" />
              Nova skill
            </Button>
          </div>
        )
      }
    >
      {profile.level === "person" && !policy.personalSkills && (
        <p className="max-w-[65ch] text-sm">
          A organização desligou as skills pessoais: as suas ficam guardadas, mas não chegam aos agentes.
        </p>
      )}
      {skills.length === 0 && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          {canEdit
            ? "Nenhuma skill ainda. Vale criar uma para o que você explica sempre que pede a mesma coisa, como revisar uma migração ou abrir um MR. A nova já vem com um exemplo para adaptar; também dá para importar uma pronta, no formato Agent Skills, de um .zip ou .tar.gz."
            : "Nenhuma skill neste perfil."}
        </p>
      )}
      {skills.length > 0 && (
        <ul className="flex flex-col divide-y divide-border border-y border-border">
          {skills.map((s) => (
            <SkillRow
              key={s.id}
              skill={s}
              canEdit={canEdit}
              // Dispensar é de quem usa agentes, e só o que não é dele.
              canDismiss={profile.level !== "person" && composes}
              dismissed={profile.dismissed.includes(s.id)}
              composed={composed}
              onEdit={onEdit}
              onDuplicate={onDuplicate}
            />
          ))}
        </ul>
      )}
    </SettingsGroupBlock>
  )
}

function ImportButton({ level, onEdit }: Pick<SkillsBlockProps, "level" | "onEdit">) {
  const input = useRef<HTMLInputElement>(null)
  const read = useMutation({
    mutationFn: (file: File) => api.importSkill(level, file),
    onSuccess: (files) => onEdit({ files, imported: true }),
    onError: toastError("Não foi possível importar a skill"),
  })
  return (
    <>
      <input
        ref={input}
        type="file"
        accept=".zip,.gz,.tgz"
        className="hidden"
        aria-label="Arquivo da skill"
        onChange={(e) => {
          const file = e.target.files?.[0]
          // Escolher o mesmo arquivo de novo também conta.
          e.target.value = ""
          if (file) read.mutate(file)
        }}
      />
      <Button
        variant="outline"
        size="sm"
        className="pointer-coarse:h-11"
        disabled={read.isPending}
        onClick={() => input.current?.click()}
      >
        {read.isPending ? <Spinner data-icon="inline-start" /> : <FileUpIcon data-icon="inline-start" />}
        Importar
      </Button>
    </>
  )
}

interface SkillRowProps {
  skill: ProfileItem
  canEdit: boolean
  canDismiss: boolean
  dismissed: boolean
  composed: ComposedSkill[]
  onEdit: (draft: SkillDraft) => void
  onDuplicate: (skill: ProfileItem, from: HTMLElement) => void
}

function SkillRow({ skill, canEdit, canDismiss, dismissed, composed, onEdit, onDuplicate }: SkillRowProps) {
  const [open, setOpen] = useState(false)
  const mine = composed.find((s) => s.id === skill.id)
  const state = mine ? skillStateLabel(mine, composed) : skill.enabled ? "" : "desligada"
  return (
    <li>
      <Collapsible open={open} onOpenChange={setOpen}>
        <CollapsibleTrigger className="group flex w-full items-start gap-2 rounded-md py-2 text-left outline-none hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:min-h-11">
          <ChevronRightIcon
            aria-hidden
            className="mt-0.5 size-4 shrink-0 text-muted-foreground transition-transform group-data-panel-open:rotate-90 motion-reduce:transition-none"
          />
          <span className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <span className="font-mono text-sm font-medium break-all">{skill.name}</span>
              {skill.required && <Badge variant="outline">obrigatória</Badge>}
              {skill.commands && <Badge variant="outline">traz comandos</Badge>}
              {state && <Badge variant="secondary">{state}</Badge>}
            </span>
            <span className="line-clamp-2 text-sm break-words text-muted-foreground">{skill.description}</span>
          </span>
        </CollapsibleTrigger>
        <CollapsibleContent>
          <SkillDetail
            skill={skill}
            canEdit={canEdit}
            canDismiss={canDismiss && !skill.required}
            dismissed={dismissed}
            onEdit={onEdit}
            onDuplicate={onDuplicate}
          />
        </CollapsibleContent>
      </Collapsible>
    </li>
  )
}

function SkillDetail({ skill, canEdit, canDismiss, dismissed, onEdit, onDuplicate }: Omit<SkillRowProps, "composed">) {
  const refresh = useRefreshProfiles()
  const detail = useQuery({ queryKey: queryKeys.profileItem(skill.id), queryFn: () => api.getProfileItem(skill.id) })
  const setState = useMutation({
    mutationFn: (to: Partial<Pick<ProfileItem, "enabled" | "required">>) =>
      api.setSkillState(skill.id, { enabled: skill.enabled, required: skill.required, ...to }),
    onSettled: refresh,
    onError: toastError("Não foi possível mudar a skill"),
  })
  const dismiss = useMutation({
    mutationFn: (off: boolean) => api.dismissSkill(skill.id, off),
    onSettled: refresh,
    onError: toastError("Não foi possível mudar a skill"),
  })
  const remove = useMutation({
    mutationFn: () => api.deleteProfileItem(skill.id),
    onSuccess: refresh,
    onError: toastError("Não foi possível excluir a skill"),
  })
  return (
    <div className="flex flex-col gap-3 pb-4 pl-6">
      <p className="text-xs text-muted-foreground">
        <span className="inline-block first-letter:uppercase">{savedBy(skill)}</span> · {formatSize(skill.size)}
      </p>
      {detail.isPending && <Skeleton className="h-32 w-full" />}
      {detail.isError && <LoadError what="a skill" error={detail.error} onRetry={() => void detail.refetch()} />}
      {detail.data && <FileViewer files={detail.data.files ?? {}} />}
      <ItemHistory item={skill} canEdit={canEdit} />
      {canDismiss && (
        <HelpSwitch
          id={`dismiss-${skill.id}`}
          label="Usar nos meus agentes"
          help="Desligar vale só para você."
          checked={!dismissed}
          disabled={dismiss.isPending}
          onChange={(on) => dismiss.mutate(!on)}
        />
      )}
      {canEdit && (
        <>
          <HelpSwitch
            id={`enabled-${skill.id}`}
            label="Ligada"
            help={
              skill.level === "person"
                ? "Desligada, fica guardada e não vai para as suas sandboxes."
                : "Desligada, fica guardada e não vai para as sandboxes de ninguém."
            }
            checked={skill.enabled}
            disabled={setState.isPending}
            onChange={(enabled) => setState.mutate({ enabled })}
          />
          {skill.level !== "person" && (
            <HelpSwitch
              id={`required-${skill.id}`}
              label="Obrigatória"
              help="As pessoas não podem dispensá-la. O agente continua decidindo quando usar."
              checked={skill.required}
              disabled={setState.isPending}
              onChange={(required) => setState.mutate({ required })}
            />
          )}
          <div className="flex items-center gap-1">
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={!detail.data}
              onClick={() => detail.data && onEdit({ item: detail.data, files: detail.data.files ?? {} })}
            >
              Editar
            </Button>
            <DuplicateButton
              text
              name={`a skill ${skill.name}`}
              disabled={!detail.data}
              onDuplicate={(from) => detail.data && onDuplicate(detail.data, from)}
            />
            <ConfirmDeleteButton
              label={`Excluir a skill ${skill.name}`}
              title={`Excluir a skill ${skill.name}?`}
              description="As versões guardadas vão junto, e não dá para desfazer. Para parar de usá-la sem perder nada, desligue."
              confirmLabel="Excluir"
              disabled={remove.isPending}
              onConfirm={() => remove.mutate()}
            />
          </div>
        </>
      )}
    </div>
  )
}
