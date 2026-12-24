import { useRef, useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ChevronRightIcon, PencilIcon, PlusIcon, Trash2Icon, TriangleAlertIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import {
  api,
  ApiError,
  SSO_PROVIDER,
  type Access,
  type GroupLink,
  type LoginGroups,
  type MemberState,
  type ReceivedGroup,
  type Team,
} from "@/lib/api"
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
  const leftover = !!old.data && (old.data.source === "scim" || old.data.claim !== "" || old.data.links.length > 0)
  const sources = [
    ...(access.sso || leftover ? [{ id: SSO_PROVIDER, name: "SSO da instalação" }] : []),
    // O Google não informa os grupos de ninguém no login.
    ...access.providers.filter((p) => p.kind === "oidc"),
  ]
  return (
    <SettingsGroupBlock title="Grupos e times">
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Quem está em um grupo do provedor entra no time ligado a ele, e sai quando deixa o grupo. Quem foi incluído à
        mão continua no time.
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
  const fromSCIM = groups.data.source === "scim"
  const ruled = fromSCIM || groups.data.claim !== "" || groups.data.links.length > 0
  const stopped = ruled && groups.data.stopped && STOPPED[groups.data.stopped]
  const doubts = fromSCIM && !stopped ? toCheck(groups.data) : 0
  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center gap-3">
        <div className="flex min-w-0 flex-1 flex-col">
          <span className="truncate text-sm font-medium">{name}</span>
          <span className="text-xs wrap-anywhere text-muted-foreground">
            <Summary groups={groups.data} />
          </span>
          {stopped && <Warning>{stopped}</Warning>}
          {doubts > 0 && (
            <Warning>
              {doubts === 1 ? "1 ligação espera" : `${doubts} ligações esperam`} você conferir: o grupo foi renomeado,
              apagado ou ainda não foi escolhido. Até lá, ninguém entra por ela. Edite para ver qual.
            </Warning>
          )}
          {!fromSCIM && groups.data.scim && groups.data.received.length > 0 && (
            <span className="mt-1 max-w-[65ch] text-xs text-pretty text-muted-foreground">
              Este provedor também manda grupos por SCIM. Para valerem na hora, edite e escolha essa origem.
            </span>
          )}
          {!fromSCIM && groups.data.problem && (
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
      <Received groups={groups.data} teams={teams.data} />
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
  scim_off:
    "O SCIM deste provedor está desligado, e os grupos pararam. Ligue-o em Contas pelo provedor, ou edite e volte a usar os do login.",
}

/** O grupo de uma ligação já não é, sem dúvida, o que alguém escolheu. */
function doubt(received: ReceivedGroup[], group: string, groupId?: string): string | undefined {
  if (!groupId) return "ninguém escolheu ainda o grupo recebido"
  const now = received.find((r) => r.id === groupId)
  if (!now) return "o provedor apagou este grupo"
  return now.name === group ? undefined : `no provedor, ele agora se chama ${now.name}`
}

function toCheck({ received, links, adminGroup, adminGroupId }: LoginGroups): number {
  const all = links.map((l) => doubt(received, l.group, l.groupId))
  if (adminGroup) all.push(doubt(received, adminGroup, adminGroupId))
  return all.filter(Boolean).length
}

/** Por que cada membro não entra, e o que fazer. */
const PENDING: { id: MemberState; text: (n: number) => string }[] = [
  {
    id: "unknown",
    text: (n) =>
      `${n === 1 ? "1 não é uma pessoa" : `${n} não são pessoas`} que este provedor mandou, e não entra no time`,
  },
  { id: "conflict", text: (n) => `${n} com mais de uma conta: resolva em Contas pelo provedor` },
  { id: "off", text: (n) => (n === 1 ? "1 desligada" : `${n} desligadas`) },
  { id: "waiting", text: (n) => `${n} ainda sem conta: entra no time no primeiro login` },
]

/** Os grupos que o provedor mandou, e a que time cada um está ligado. */
function Received({ groups, teams }: { groups: LoginGroups; teams: Team[] }) {
  const { received, links, source } = groups
  if (source !== "scim" && !groups.scim) return null
  if (received.length === 0) {
    return source === "scim" && !groups.stopped ? (
      <p className="max-w-[65ch] text-xs text-pretty text-muted-foreground">
        O provedor ainda não mandou nenhum grupo. Inclua-os no que ele envia por SCIM.
      </p>
    ) : null
  }
  const destiny = (g: ReceivedGroup) => {
    if (source !== "scim") return ""
    const to = links
      .filter((l) => l.groupId === g.id)
      .map((l) => teams.find((t) => t.id === l.teamId)?.name ?? "time apagado")
    if (groups.adminGroupId === g.id) to.push("administradores")
    return to.join(", ")
  }
  return (
    <details className="group max-w-2xl">
      <summary className="flex min-h-8 cursor-pointer list-none items-center gap-2 rounded-sm text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:min-h-11 [&::-webkit-details-marker]:hidden">
        <ChevronRightIcon aria-hidden className="size-4 shrink-0 text-muted-foreground group-open:rotate-90" />
        Grupos recebidos
        <span className="text-xs text-muted-foreground tabular-nums">{received.length}</span>
      </summary>
      <ul className="flex flex-col gap-2.5 pt-1 pb-3 pl-6 text-xs">
        {received.map((g) => {
          const shown = destiny(g)
          return (
            <li key={g.id} className="flex flex-col gap-0.5">
              <span className="wrap-anywhere">
                <span className="font-mono">{g.name}</span>
                <span className="text-muted-foreground">
                  {" "}
                  · {g.members === 1 ? "1 membro" : `${g.members} membros`} ·{" "}
                  {shown ? `ligado a ${shown}` : "sem ligação"}
                </span>
              </span>
              {PENDING.filter((p) => g.pending[p.id]).map((p) => {
                const names = g.issues.filter((i) => i.state === p.id).map((i) => i.name)
                const rest = g.pending[p.id]! - names.length
                return (
                  <span key={p.id} className="wrap-anywhere text-muted-foreground">
                    {p.text(g.pending[p.id]!)}
                    {names.length > 0 && ` (${names.join(", ")}${rest > 0 ? ` e mais ${rest}` : ""})`}.
                  </span>
                )
              })}
            </li>
          )
        })}
      </ul>
    </details>
  )
}

function Warning({ children }: { children: ReactNode }) {
  return (
    <span className="mt-1 flex max-w-[65ch] items-start gap-1.5 text-xs wrap-anywhere">
      <TriangleAlertIcon aria-hidden className="mt-px size-3.5 shrink-0 text-warning" />
      <span>{children}</span>
    </span>
  )
}

function Summary({ groups: { source, claim, links, adminGroup } }: { groups: LoginGroups }) {
  const linked =
    links.length === 0 ? "nenhum grupo ligado" : links.length === 1 ? "1 ligação" : `${links.length} ligações`
  if (source === "login" && !claim) {
    return links.length === 0 ? "Desligado" : `Desligado, com ${linked} à espera do nome do campo`
  }
  return (
    <>
      {source === "scim" ? (
        "Vêm do SCIM e valem na hora"
      ) : (
        <>
          Vêm do login, no campo <span className="font-mono">{claim}</span>
        </>
      )}{" "}
      · {linked}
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
  const [source, setSource] = useState(saved.source)
  const fromSCIM = source === "scim"
  const { received } = saved
  const [claim, setClaim] = useState(saved.claim)
  const [links, setLinks] = useState(() => saved.links.map((link, key) => ({ ...link, key })))
  const [admins, setAdmins] = useState(saved.adminGroup !== "")
  const [adminGroup, setAdminGroup] = useState(saved.adminGroup)
  const [adminGroupId, setAdminGroupId] = useState(saved.adminGroupId)
  const change = (key: number, patch: Partial<GroupLink>) =>
    setLinks((all) => all.map((l) => (l.key === key ? { ...l, ...patch } : l)))
  const save = useMutation({
    mutationFn: () =>
      api.setLoginGroups(saved.provider, {
        source,
        claim: claim.trim(),
        adminGroup: admins ? adminGroup.trim() : "",
        ...(fromSCIM && admins && { adminGroupId }),
        links: links.map(({ group, groupId, teamId, role }) => ({
          group: group.trim(),
          ...(fromSCIM && { groupId }),
          teamId,
          role,
        })),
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
  const adminDoubt = adminGroup ? doubt(received, adminGroup, adminGroupId) : undefined
  const ready =
    links.every((l) => l.group.trim() && l.teamId) &&
    (!admins || (adminGroup.trim() && (fromSCIM ? adminGroupId : claim.trim())))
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
        {(saved.scim || saved.source === "scim") && (
          <Field>
            <FieldLabel htmlFor={`${id}-source`}>De onde vêm os grupos</FieldLabel>
            <OptionSelect
              id={`${id}-source`}
              describedBy={`${id}-source-help`}
              options={SOURCES.map((s) => (s.value === "scim" && !saved.scim ? { ...s, unavailable: "desligado" } : s))}
              value={source}
              onChange={(v) => setSource(v as LoginGroups["source"])}
            />
            <FieldDescription id={`${id}-source-help`}>
              {fromSCIM
                ? "O provedor avisa a cada mudança, e a pessoa ganha ou perde o time na hora. O token do login não conta. Ao salvar, quem está nos grupos entra; quem ficar sem ligação sai no próximo login."
                : "Valem no próximo login de cada pessoa. Os grupos que o provedor manda por SCIM não contam."}
            </FieldDescription>
          </Field>
        )}
        {!fromSCIM && (
          <TextField
            id={`${id}-claim`}
            label="Campo do token com os grupos"
            placeholder="groups"
            mono
            value={claim}
            onChange={setClaim}
            help="O nome exato, como o provedor o envia no ID token. Vazio, os grupos não valem. Use um campo que só quem administra o provedor possa mudar."
          />
        )}
        <div role="group" aria-labelledby={`${id}-links`} className="flex flex-col gap-2">
          <span id={`${id}-links`} className="text-sm font-medium">
            Ligações
          </span>
          {teams.length === 0 ? (
            <p className="text-sm text-muted-foreground">Crie um time antes, em Times, para ligar um grupo a ele.</p>
          ) : fromSCIM && received.length === 0 && links.length === 0 ? (
            <p className="text-sm text-muted-foreground">
              O provedor ainda não mandou nenhum grupo. Salve assim, e ligue-os quando chegarem.
            </p>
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
                  received={fromSCIM ? received : undefined}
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
              {fromSCIM
                ? "Quem está nele administra a plataforma inteira, e vira desenvolvedor na hora em que sai, mesmo que antes fosse auditor. Os administradores escolhidos à mão continuam. O último administrador ativo mantém o papel."
                : "Quem está nele administra a plataforma inteira. Quem não está vira desenvolvedor no próximo login por este provedor, também auditores e administradores escolhidos à mão. Só o último administrador ativo mantém o papel."}
            </FieldDescription>
          </FieldContent>
          <Switch id={`${id}-admins`} checked={admins} onCheckedChange={setAdmins} />
        </Field>
        {admins && fromSCIM && (
          <Field>
            <FieldLabel htmlFor={`${id}-admin-group`}>Grupo dos administradores</FieldLabel>
            <ReceivedSelect
              id={`${id}-admin-group`}
              describedBy={adminDoubt && `${id}-admin-doubt`}
              received={received}
              group={adminGroup}
              groupId={adminGroupId}
              onChange={(g) => {
                setAdminGroup(g.name)
                setAdminGroupId(g.id)
              }}
            />
            {adminDoubt && <Doubt id={`${id}-admin-doubt`} group={adminGroup} why={adminDoubt} />}
          </Field>
        )}
        {admins && !fromSCIM && (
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

const SOURCES = [
  { value: "login", label: "Do token, a cada login" },
  { value: "scim", label: "Do provedor, por SCIM" },
]

/** Escolhe um grupo recebido. O que deixou de ser o escolhido aparece à parte; Doubt diz o motivo. */
function ReceivedSelect({
  id,
  label,
  describedBy,
  received,
  group,
  groupId,
  autoFocus,
  onChange,
}: {
  id: string
  label?: string
  describedBy?: string
  received: ReceivedGroup[]
  group: string
  groupId?: string
  autoFocus?: boolean
  onChange: (group: ReceivedGroup) => void
}) {
  const why = group && doubt(received, group, groupId)
  return (
    <OptionSelect
      id={id}
      label={label}
      describedBy={describedBy}
      autoFocus={autoFocus}
      options={[
        ...(why ? [{ value: STALE, label: `${group} (confira)` }] : []),
        ...received.map((r) => ({ value: r.id, label: r.name })),
      ]}
      value={why ? STALE : (groupId ?? "")}
      placeholder="Escolha o grupo"
      onChange={(value) => {
        const chosen = received.find((r) => r.id === value)
        if (chosen) onChange(chosen)
      }}
    />
  )
}

const STALE = "confira"

function Doubt({ id, group, why }: { id: string; group: string; why: string }) {
  return (
    <div id={id} className="col-span-full">
      <Warning>
        <span className="font-mono">{group}</span>: {why}. Escolha o grupo certo ou desfaça a ligação.
      </Warning>
    </div>
  )
}

const ROW =
  "grid grid-cols-[minmax(0,1fr)_auto] gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_8.5rem_2rem] pointer-coarse:sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_8.5rem_2.75rem]"

function LinkRow({
  id,
  position,
  link,
  received,
  isNew,
  teams,
  onChange,
  onRemove,
}: {
  id: string
  position: number
  link: GroupLink
  /** Os do SCIM, para escolher um; sem eles, o nome é digitado. */
  received?: ReceivedGroup[]
  isNew: boolean
  teams: Team[]
  onChange: (patch: Partial<GroupLink>) => void
  onRemove: () => void
}) {
  const why = received && link.group ? doubt(received, link.group, link.groupId) : undefined
  return (
    <div className={`${ROW} items-end border-b border-border pb-3 sm:border-0 sm:pb-0`}>
      <Field className="max-sm:col-span-2">
        <FieldLabel htmlFor={`${id}-group`} className="sm:hidden">
          Grupo no provedor
        </FieldLabel>
        {received ? (
          <ReceivedSelect
            id={`${id}-group`}
            label={`Grupo no provedor da ligação ${position}`}
            received={received}
            group={link.group}
            groupId={link.groupId}
            describedBy={why && `${id}-doubt`}
            autoFocus={isNew}
            onChange={(g) => onChange({ group: g.name, groupId: g.id })}
          />
        ) : (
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
        )}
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
      {why && <Doubt id={`${id}-doubt`} group={link.group} why={why} />}
    </div>
  )
}
