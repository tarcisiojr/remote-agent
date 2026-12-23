import { useRef, useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PencilIcon, PlusIcon, Trash2Icon, TriangleAlertIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { api, ApiError, SSO_PROVIDER, type Access, type GroupLink, type LoginGroups, type Team } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { LoadError } from "./load-error"
import { TextField } from "./login-providers-block"
import { SettingsGroupBlock } from "./settings-section"
import { TEAM_ROLES } from "./teams/team-roles"

const WHEN = new Intl.DateTimeFormat("pt-BR", { dateStyle: "short", timeStyle: "short" })

/** Que grupos de cada provedor de login colocam as pessoas em que times. */
export function LoginGroupsBlock({ access }: { access: Access }) {
  // Sem o SSO, as regras dele aparecem enquanto existirem: alguém precisa poder tirá-las.
  const old = useQuery({
    queryKey: queryKeys.loginGroups(SSO_PROVIDER),
    queryFn: () => api.getLoginGroups(SSO_PROVIDER),
    enabled: !access.sso,
  })
  const leftover = !!old.data && (old.data.claim !== "" || old.data.links.length > 0)
  const sources = [
    ...(access.sso || leftover ? [{ id: SSO_PROVIDER, name: "SSO da instalação" }] : []),
    // O Google não informa os grupos de ninguém no login.
    ...access.providers.filter((p) => p.kind === "oidc"),
  ]
  return (
    <SettingsGroupBlock title="Grupos e times">
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Quem está em um grupo do provedor entra no time ligado a ele, e sai quando deixa o grupo. Vale no próximo login
        de cada pessoa. Quem foi incluído à mão continua no time.
      </p>
      {sources.length === 0 ? (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Nenhum provedor daqui informa grupos. Adicione um OpenID Connect em Provedores para ligá-los a times.
        </p>
      ) : (
        <ul className="flex flex-col divide-y divide-border border-y border-border">
          {sources.map((s) => (
            <li key={s.id} className="py-2.5">
              <Source id={s.id} name={s.name} />
            </li>
          ))}
        </ul>
      )}
    </SettingsGroupBlock>
  )
}

function Source({ id, name }: { id: string; name: string }) {
  const [editing, setEditing] = useState(false)
  const groups = useQuery({ queryKey: queryKeys.loginGroups(id), queryFn: () => api.getLoginGroups(id) })
  const teams = useQuery({ queryKey: queryKeys.teams, queryFn: () => api.listTeams() })
  const failed = [groups, teams].find((q) => q.isError)
  if (failed?.error) {
    return <LoadError what={`os grupos de ${name}`} error={failed.error} onRetry={() => void failed.refetch()} />
  }
  if (!groups.data || !teams.data) {
    return <Skeleton className="h-10 w-full" />
  }
  if (editing) {
    return <GroupsForm name={name} saved={groups.data} teams={teams.data} onClose={() => setEditing(false)} />
  }
  const ruled = groups.data.claim !== "" || groups.data.links.length > 0
  const stopped = ruled && groups.data.stopped && STOPPED[groups.data.stopped]
  return (
    <div className="flex items-center gap-3">
      <div className="flex min-w-0 flex-1 flex-col">
        <span className="truncate text-sm font-medium">{name}</span>
        <span className="text-xs wrap-anywhere text-muted-foreground">
          <Summary groups={groups.data} />
        </span>
        {stopped && <Warning>{stopped}</Warning>}
        {groups.data.problem && (
          <Warning>
            Um login veio sem os grupos
            {groups.data.problemAt && ` em ${WHEN.format(new Date(groups.data.problemAt))}`}: {groups.data.problem}.
            Ninguém saiu de time por isso.
          </Warning>
        )}
      </div>
      <Button
        variant="ghost"
        size="icon-sm"
        className="pointer-coarse:size-11"
        aria-label={`Editar os grupos de ${name}`}
        title="Editar"
        onClick={() => setEditing(true)}
      >
        <PencilIcon />
      </Button>
    </div>
  )
}

/** Por que os grupos não valem, e o que fazer. */
const STOPPED = {
  absent:
    "A instalação não tem mais este login, e os grupos dele não valem. Quem entrou por eles continua nos times e pode ser tirado à mão.",
  moved:
    "O endereço do provedor mudou, e os grupos pararam: os nomes podem ser de outra organização. Confira as ligações e salve para voltarem a valer.",
  disabled: "Este provedor está desligado, e os grupos dele não valem.",
}

function Warning({ children }: { children: ReactNode }) {
  return (
    <span className="mt-1 flex max-w-[65ch] items-start gap-1.5 text-xs wrap-anywhere">
      <TriangleAlertIcon aria-hidden className="mt-px size-3.5 shrink-0 text-warning" />
      <span>{children}</span>
    </span>
  )
}

function Summary({ groups: { claim, links, adminGroup } }: { groups: LoginGroups }) {
  const linked =
    links.length === 0 ? "nenhum grupo ligado" : links.length === 1 ? "1 ligação" : `${links.length} ligações`
  if (!claim) {
    return links.length === 0 ? "Desligado" : `Desligado, com ${linked} à espera do nome do campo`
  }
  return (
    <>
      Campo <span className="font-mono">{claim}</span> · {linked}
      {adminGroup && (
        <>
          {" · "}administradores: <span className="font-mono">{adminGroup}</span>
        </>
      )}
    </>
  )
}

function GroupsForm({
  name,
  saved,
  teams,
  onClose,
}: {
  name: string
  saved: LoginGroups
  teams: Team[]
  onClose: () => void
}) {
  const queryClient = useQueryClient()
  const id = `groups-${saved.provider}`
  const added = useRef(saved.links.length)
  const addButton = useRef<HTMLButtonElement>(null)
  const [claim, setClaim] = useState(saved.claim)
  const [links, setLinks] = useState(() => saved.links.map((link, key) => ({ ...link, key })))
  const [admins, setAdmins] = useState(saved.adminGroup !== "")
  const [adminGroup, setAdminGroup] = useState(saved.adminGroup)
  const change = (key: number, patch: Partial<GroupLink>) =>
    setLinks((all) => all.map((l) => (l.key === key ? { ...l, ...patch } : l)))
  const save = useMutation({
    mutationFn: () =>
      api.setLoginGroups(saved.provider, {
        claim: claim.trim(),
        adminGroup: admins ? adminGroup.trim() : "",
        links: links.map(({ group, teamId, role }) => ({ group: group.trim(), teamId, role })),
        revision: saved.revision,
      }),
    onSuccess: async () => {
      toast.success(`Grupos de ${name} salvos`)
      onClose()
      await queryClient.invalidateQueries({ queryKey: queryKeys.access })
    },
    onError: async (err) => {
      toastError("Não foi possível salvar os grupos")(err)
      if (err instanceof ApiError && err.status === 409) {
        // As regras são outras: reabrir mostra as de agora, e não apaga a mudança de ninguém.
        onClose()
        await queryClient.invalidateQueries({ queryKey: queryKeys.access })
      }
    },
  })
  const ready = links.every((l) => l.group.trim() && l.teamId) && (!admins || (adminGroup.trim() && claim.trim()))
  return (
    <form
      className="max-w-2xl py-1"
      aria-label={`Grupos de ${name}`}
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) save.mutate()
      }}
    >
      <FieldGroup>
        <h4 className="text-sm font-medium">{name}</h4>
        <TextField
          id={`${id}-claim`}
          label="Campo do token com os grupos"
          placeholder="groups"
          mono
          value={claim}
          onChange={setClaim}
          help="O nome exato, como o provedor o envia no ID token. Vazio, os grupos não valem. Use um campo que só quem administra o provedor possa mudar."
        />
        <div role="group" aria-labelledby={`${id}-links`} className="flex flex-col gap-2">
          <span id={`${id}-links`} className="text-sm font-medium">
            Ligações
          </span>
          {teams.length === 0 ? (
            <p className="text-sm text-muted-foreground">Crie um time antes, em Times, para ligar um grupo a ele.</p>
          ) : (
            <>
              {links.length > 0 && (
                <div aria-hidden className={`${ROW} hidden text-xs text-muted-foreground sm:grid`}>
                  <span>Grupo no provedor</span>
                  <span>Time</span>
                  <span>Papel no time</span>
                </div>
              )}
              {links.map((l, i) => (
                <LinkRow
                  key={l.key}
                  id={`${id}-${l.key}`}
                  position={i + 1}
                  link={l}
                  isNew={l.key >= saved.links.length}
                  teams={teams}
                  onChange={(patch) => change(l.key, patch)}
                  onRemove={() => {
                    setLinks((all) => all.filter((o) => o.key !== l.key))
                    addButton.current?.focus()
                  }}
                />
              ))}
              <Button
                ref={addButton}
                type="button"
                variant="outline"
                size="sm"
                className="self-start pointer-coarse:h-11"
                onClick={() => {
                  const key = added.current++
                  setLinks((all) => [...all, { key, group: "", teamId: "", role: "member" }])
                }}
              >
                <PlusIcon data-icon="inline-start" />
                Ligar grupo
              </Button>
            </>
          )}
        </div>
        <Field orientation="horizontal">
          <FieldContent>
            <FieldLabel htmlFor={`${id}-admins`}>Um grupo dá acesso de administrador</FieldLabel>
            <FieldDescription>
              Quem está nele administra a plataforma inteira. Quem não está vira desenvolvedor no próximo login por este
              provedor, também auditores e administradores escolhidos à mão. Só o último administrador ativo mantém o
              papel.
            </FieldDescription>
          </FieldContent>
          <Switch id={`${id}-admins`} checked={admins} onCheckedChange={setAdmins} />
        </Field>
        {admins && (
          <TextField
            id={`${id}-admin-group`}
            label="Grupo dos administradores"
            mono
            value={adminGroup}
            onChange={setAdminGroup}
            help={claim.trim() ? undefined : "Preencha antes o campo do token com os grupos."}
          />
        )}
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready || save.isPending}>
            {save.isPending && <Spinner data-icon="inline-start" />}
            Salvar
          </Button>
          <Button type="button" size="sm" variant="ghost" className="pointer-coarse:h-11" onClick={onClose}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}

const ROW =
  "grid grid-cols-[minmax(0,1fr)_auto] gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_8.5rem_2rem] pointer-coarse:sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_8.5rem_2.75rem]"

function LinkRow({
  id,
  position,
  link,
  isNew,
  teams,
  onChange,
  onRemove,
}: {
  id: string
  position: number
  link: GroupLink
  isNew: boolean
  teams: Team[]
  onChange: (patch: Partial<GroupLink>) => void
  onRemove: () => void
}) {
  return (
    <div className={`${ROW} items-end border-b border-border pb-3 sm:border-0 sm:pb-0`}>
      <Field className="max-sm:col-span-2">
        <FieldLabel htmlFor={`${id}-group`} className="sm:hidden">
          Grupo no provedor
        </FieldLabel>
        <Input
          id={`${id}-group`}
          aria-label={`Grupo no provedor da ligação ${position}`}
          autoFocus={isNew}
          autoComplete="off"
          autoCapitalize="none"
          className="font-mono pointer-coarse:h-11"
          value={link.group}
          onChange={(e) => onChange({ group: e.target.value })}
        />
      </Field>
      <Field className="max-sm:col-span-2">
        <FieldLabel htmlFor={`${id}-team`} className="sm:hidden">
          Time
        </FieldLabel>
        <OptionSelect
          id={`${id}-team`}
          label={`Time da ligação ${position}`}
          options={teams.map((t) => ({ value: t.id, label: t.name }))}
          value={link.teamId}
          placeholder="Escolha o time"
          onChange={(teamId) => onChange({ teamId })}
        />
      </Field>
      <Field>
        <FieldLabel htmlFor={`${id}-role`} className="sm:hidden">
          Papel no time
        </FieldLabel>
        <OptionSelect
          id={`${id}-role`}
          label={`Papel no time da ligação ${position}`}
          options={TEAM_ROLES}
          value={link.role}
          onChange={(role) => onChange({ role: role as GroupLink["role"] })}
        />
      </Field>
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        className="justify-self-end pointer-coarse:size-11"
        aria-label={`Desfazer a ligação ${position}`}
        title="Desfazer a ligação"
        onClick={onRemove}
      >
        <Trash2Icon />
      </Button>
    </div>
  )
}
