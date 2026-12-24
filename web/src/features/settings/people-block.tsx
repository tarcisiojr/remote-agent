import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { BanIcon, KeyRoundIcon, LogOutIcon, PlusIcon, ShieldOffIcon } from "lucide-react"
import { toast } from "sonner"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Spinner } from "@/components/ui/spinner"
import { useMe } from "@/features/auth/auth-gate"
import { api, type Access, type Person, type Role } from "@/lib/api"
import { ConfirmDeleteButton, ConfirmDialog } from "./confirm-delete-button"
import { CopyRow } from "./copy-row"
import { SettingsGroupBlock } from "./settings-section"
import { queryKeys } from "@/lib/query-keys"
import { effectiveRules } from "@/lib/security"
import { toastError } from "@/lib/toast-error"

const ROLES: { value: Role; label: string }[] = [
  { value: "dev", label: "Desenvolvedor" },
  { value: "auditor", label: "Auditor" },
  { value: "admin", label: "Administrador" },
]

interface IssuedPassword {
  email: string
  password: string
}

/** Pessoas com conta: papel, bloqueio e, nas contas da plataforma, a senha. */
export function PeopleBlock({ access }: { access: Access }) {
  const [adding, setAdding] = useState(false)
  const [issued, setIssued] = useState<IssuedPassword | null>(null)
  return (
    <SettingsGroupBlock
      title="Pessoas"
      action={
        access.local &&
        !adding && (
          <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setAdding(true)}>
            <PlusIcon data-icon="inline-start" />
            Nova conta
          </Button>
        )
      }
    >
      {adding && (
        <NewPersonForm
          onCancel={() => setAdding(false)}
          onCreated={(created) => {
            setAdding(false)
            setIssued(created)
          }}
        />
      )}
      {issued && (
        <Alert className="max-w-xl">
          <KeyRoundIcon />
          <AlertTitle>Senha inicial de {issued.email}</AlertTitle>
          <AlertDescription className="flex flex-col gap-3">
            <p>Envie por um canal seguro. Ela só aparece agora, e a pessoa escolhe outra ao entrar.</p>
            <CopyRow label="Senha" value={issued.password} />
            <Button
              variant="outline"
              size="sm"
              className="self-start pointer-coarse:h-11"
              onClick={() => setIssued(null)}
            >
              Já copiei
            </Button>
          </AlertDescription>
        </Alert>
      )}
      <ul className="flex flex-col divide-y divide-border border-y border-border">
        {access.people.map((p) => (
          <PersonRow key={p.id} person={p} origin={originLabel(p, access)} onPassword={setIssued} />
        ))}
      </ul>
    </SettingsGroupBlock>
  )
}

/** De onde vem a conta, em palavras. */
function originLabel(person: Person, access: Access): string {
  if (person.origin === "local") {
    return access.local ? "senha" : "senha (login desligado)"
  }
  if (person.origin === "sso") {
    return "SSO"
  }
  return access.providers.find((p) => p.id === person.origin)?.name ?? "provedor removido"
}

function RoleSelect({
  id,
  label,
  value,
  disabled,
  onChange,
}: {
  id?: string
  label?: string
  value: Role
  disabled?: boolean
  onChange: (role: Role) => void
}) {
  return (
    <Select items={ROLES} value={value} disabled={disabled} onValueChange={(v) => v && onChange(v as Role)}>
      <SelectTrigger id={id} size="sm" aria-label={label} className="w-40 max-sm:w-37 pointer-coarse:h-11">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectGroup>
          {ROLES.map((r) => (
            <SelectItem key={r.value} value={r.value}>
              {r.label}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  )
}

function PersonRow({
  person,
  origin,
  onPassword,
}: {
  person: Person
  origin: string
  onPassword: (issued: IssuedPassword) => void
}) {
  const isMe = useMe().id === person.id
  const queryClient = useQueryClient()
  const change = useMutation({
    mutationFn: (to: Partial<Pick<Person, "role" | "disabled">>) =>
      api.setPersonAccess(person.id, { role: person.role, disabled: person.disabled, ...to }),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.access }),
    onError: toastError("Não foi possível mudar o acesso"),
  })
  const reset = useMutation({
    mutationFn: () => api.resetPersonPassword(person.id),
    onSuccess: ({ password }) => onPassword({ email: person.email, password }),
    onError: toastError("Não foi possível gerar a senha"),
  })
  const end = useMutation({
    mutationFn: () => api.endPersonLogins(person.id),
    onSuccess: ({ ended }) => toast.success(endedText(person.name || person.email, ended)),
    onError: toastError("Não foi possível encerrar os logins"),
  })
  const resetFactor = useMutation({
    mutationFn: () => api.resetPersonSecondFactor(person.id),
    onSuccess: () => {
      toast.success(`O segundo fator de ${person.name || person.email} foi zerado`)
      return queryClient.invalidateQueries({ queryKey: queryKeys.access })
    },
    onError: toastError("Não foi possível zerar o segundo fator"),
  })
  const organization = useQuery({ queryKey: queryKeys.organization, queryFn: () => api.getOrganization() })
  const rule = organization.data && effectiveRules(organization.data.policy).login.secondFactor.value
  const demanded = rule === "everyone" || (rule === "admins" && person.role === "admin")
  /** Virar administrador passa a exigir dela o que ela não tem. */
  const promotionStops = rule === "admins" && person.origin === "local" && !person.secondFactor
  const [promoting, setPromoting] = useState(false)
  const busy = change.isPending || reset.isPending || end.isPending || resetFactor.isPending
  return (
    <li className="flex flex-col gap-2 py-2.5 sm:flex-row sm:items-center sm:gap-3">
      <div className="flex min-w-0 flex-1 flex-col">
        <span className="flex min-w-0 items-center gap-2 text-sm">
          <span className="truncate font-medium">{person.name || person.email}</span>
          {isMe && <span className="shrink-0 text-xs text-muted-foreground">você</span>}
          {person.disabled && <Badge variant="destructive">bloqueada</Badge>}
        </span>
        <span className="text-xs wrap-anywhere text-muted-foreground">
          {person.email} · {origin}
          {person.secondFactor && " e segundo fator"}
          {person.blockedByProvider ? ", bloqueada por SCIM" : person.managed && ", por SCIM"}
        </span>
      </div>
      <div className="flex shrink-0 flex-wrap items-center gap-1 max-sm:gap-0">
        <span title={person.roleFixed ? "O papel vem do provedor de login" : undefined}>
          <RoleSelect
            label={`Papel de ${person.name}`}
            value={person.role}
            disabled={isMe || person.roleFixed || busy}
            onChange={(role) => (role === "admin" && promotionStops ? setPromoting(true) : change.mutate({ role }))}
          />
        </span>
        <ConfirmDialog
          open={promoting}
          onOpenChange={setPromoting}
          title={`Tornar ${person.name} administrador?`}
          description="A organização exige o segundo fator de quem administra, e esta pessoa ainda não tem um. Ela sai na hora de todos os navegadores e liga o dela ao entrar. Até lá, os tokens de API e a conversa pelo chat dela não funcionam."
          confirmLabel="Tornar administrador"
          onConfirm={() => change.mutate({ role: "admin" })}
        />
        {!isMe && !person.disabled && (
          <ConfirmDeleteButton
            label={`Encerrar os logins de ${person.name}`}
            title={`Encerrar os logins de ${person.name}?`}
            description="A pessoa sai na hora de todos os navegadores, com os terminais e previews abertos neles, e pode entrar de novo. Os agentes continuam nas sandboxes, e os tokens de API e as contas de chat ligadas continuam valendo. Para impedir que ela volte, bloqueie."
            confirmLabel="Encerrar logins"
            icon={<LogOutIcon />}
            className=""
            disabled={busy}
            onConfirm={() => end.mutate()}
          />
        )}
        {!isMe && person.origin === "local" && !person.disabled && (
          <ConfirmDeleteButton
            label={`Gerar nova senha para ${person.name}`}
            title={`Gerar nova senha para ${person.name}?`}
            description="A senha atual deixa de valer e a pessoa sai de todos os navegadores. Os tokens de API dela são apagados, e as contas de chat, desligadas: os scripts param, e ela liga o chat de novo. A nova senha aparece uma vez, para você enviar, e a pessoa é avisada."
            confirmLabel="Gerar senha"
            icon={<KeyRoundIcon />}
            className=""
            disabled={busy}
            onConfirm={() => reset.mutate()}
          />
        )}
        {!isMe && person.secondFactor && (
          <ConfirmDeleteButton
            label={`Zerar o segundo fator de ${person.name}`}
            title={`Zerar o segundo fator de ${person.name}?`}
            description={`Use quando a pessoa perdeu o celular e os códigos de recuperação. Confirme antes, por outro canal, que o pedido é dela. Ela é avisada e sai de todos os navegadores. ${
              demanded
                ? "A organização o exige dela: ela liga outro ao entrar e, até lá, os tokens de API e a conversa pelo chat dela não funcionam."
                : "Depois, ela entra só com a senha."
            }`}
            confirmLabel="Zerar segundo fator"
            icon={<ShieldOffIcon />}
            className=""
            disabled={busy}
            onConfirm={() => resetFactor.mutate()}
          />
        )}
        {!isMe && !person.disabled && (
          <ConfirmDeleteButton
            label={`Bloquear ${person.name}`}
            title={`Bloquear ${person.name}?`}
            description="A pessoa sai na hora e não entra mais, e a API recusa os tokens dela. Os gatilhos dela param de acionar agentes; as sandboxes ficam guardadas."
            confirmLabel="Bloquear"
            icon={<BanIcon />}
            className=""
            disabled={busy}
            onConfirm={() => change.mutate({ disabled: true })}
          />
        )}
        {person.blockedByProvider && person.managed && (
          <span className="px-2 text-xs text-muted-foreground">Reative no provedor</span>
        )}
        {person.disabled && !(person.blockedByProvider && person.managed) && (
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={busy}
            onClick={() => change.mutate({ disabled: false })}
          >
            Liberar
          </Button>
        )}
      </div>
    </li>
  )
}

function endedText(name: string, ended: number): string {
  if (ended === 0) return `${name} não estava em nenhum navegador`
  return ended === 1 ? `${name} saiu de 1 navegador` : `${name} saiu de ${ended} navegadores`
}

function NewPersonForm({
  onCancel,
  onCreated,
}: {
  onCancel: () => void
  onCreated: (created: IssuedPassword) => void
}) {
  const queryClient = useQueryClient()
  const [name, setName] = useState("")
  const [email, setEmail] = useState("")
  const [role, setRole] = useState<Role>("dev")
  const create = useMutation({
    mutationFn: () => api.createPerson({ name: name.trim(), email: email.trim(), role }),
    onSuccess: async ({ person, password }) => {
      onCreated({ email: person.email, password })
      await queryClient.invalidateQueries({ queryKey: queryKeys.access })
    },
    onError: toastError("Não foi possível criar a conta"),
  })
  const ready = name.trim() && email.includes("@")
  return (
    <form
      className="max-w-md pb-3"
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) create.mutate()
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="person-name">Nome</FieldLabel>
          <Input
            id="person-name"
            autoFocus
            autoComplete="off"
            className="pointer-coarse:h-11"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor="person-email">E-mail</FieldLabel>
          <Input
            id="person-email"
            type="email"
            autoComplete="off"
            autoCapitalize="none"
            className="pointer-coarse:h-11"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor="person-role">Papel</FieldLabel>
          <RoleSelect id="person-role" value={role} onChange={setRole} />
        </Field>
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready || create.isPending}>
            {create.isPending && <Spinner data-icon="inline-start" />}
            Criar conta
          </Button>
          <Button type="button" size="sm" variant="ghost" className="pointer-coarse:h-11" onClick={onCancel}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}
