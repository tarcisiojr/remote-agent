import { useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { TeamReach } from "@/features/connections/team-reach"
import { connectionsAt } from "@/features/connections/use-connections"
import { api } from "@/lib/api"
import { ApiError, type Connection } from "@/lib/api/types"
import { queryKeys } from "@/lib/query-keys"
import { ALL_REPOS, NO_REPOS } from "@/lib/repo-rule"
import { hostOf, parseScopes, SCM, type ScmProvider } from "@/lib/scm"
import { toastError } from "@/lib/toast-error"
import type { ConnectionDraft } from "../duplicate/drafts"
import { ALL_LABEL } from "./connection-repos"

const PROVIDERS = [
  { value: "gitlab", label: SCM.gitlab.name },
  { value: "github", label: SCM.github.name },
] as const

const TOKENS: Record<ScmProvider, { placeholder: string; help: ReactNode }> = {
  gitlab: {
    placeholder: "glpat-…",
    help: (
      <>
        Crie em GitLab → Preferências → Tokens de acesso, com o escopo <code className="font-mono">api</code>.
      </>
    ),
  },
  github: {
    placeholder: "github_pat_…",
    help: (
      <>
        Crie em GitHub → Settings → Developer settings → Fine-grained tokens, com acesso aos repositórios que vai usar e
        as permissões <code className="font-mono">Contents</code>, <code className="font-mono">Pull requests</code> e{" "}
        <code className="font-mono">Issues</code> de leitura e escrita. Para mover cartões no GitHub Projects da sua
        conta pessoal, use um token clássico com os escopos <code className="font-mono">repo</code>,{" "}
        <code className="font-mono">project</code> e <code className="font-mono">workflow</code>.
      </>
    ),
  },
}

interface NewConnectionFormProps {
  accounts: Connection[]
  copy?: { from: string; draft: ConnectionDraft }
  /** Salva a conta, falta escolher os repositórios dela. */
  onChooseRepos: (connectionId: string) => void
  onDone: () => void
}

/** O time em que a conta é cadastrada. */
interface ForTeam {
  id: string
  people: number
  /** A lista pode ser "todos". */
  anyRepo: boolean
}

/** Conecta uma conta. Nome e alcance só aparecem quando já há outra para distinguir. */
export function NewConnectionForm({
  accounts,
  copy,
  team,
  onChooseRepos,
  onDone,
}: NewConnectionFormProps & { team?: ForTeam }) {
  const queryClient = useQueryClient()
  const servers = useQuery({ queryKey: queryKeys.connectionServers, queryFn: () => api.listConnectionServers() })
  const [provider, setProvider] = useState<ScmProvider>(copy?.draft.provider ?? "gitlab")
  const [baseUrl, setBaseUrl] = useState(copy?.draft.baseUrl ?? "")
  const [token, setToken] = useState("")
  const [name, setName] = useState(copy?.draft.name ?? "")
  const [scopes, setScopes] = useState("")
  const [preferred, setPreferred] = useState(false)
  const listed = copy?.draft.repositories
  const [reposChoice, setRepos] = useState(
    team ? "only" : !listed || listed.all ? "all" : listed.only.length > 0 ? "same" : "only"
  )
  // O que a plataforma respondeu quando a conta é a pessoal de alguém.
  const [personal, setPersonal] = useState("")
  const suggested = servers.data?.find((s) => s.provider === provider)?.baseUrl ?? ""
  const another = accounts.length > 0
  const shared = connectionsAt(accounts, baseUrl.trim() || suggested).length > 0
  // A lista do original é do servidor dele: em outro, a pessoa escolhe de novo.
  const sameServer = !!copy && hostOf(baseUrl.trim() || suggested) === hostOf(copy.draft.baseUrl)
  const canRepeat = sameServer && !!listed && !listed.all && listed.only.length > 0
  const repos = reposChoice === "same" && !canRepeat ? "only" : reposChoice

  const connect = useMutation({
    mutationFn: (confirm: boolean) =>
      api.createConnection(
        {
          provider,
          token: token.trim(),
          baseUrl: baseUrl.trim() || undefined,
          name: name.trim() || undefined,
          scopes: parseScopes(scopes),
          default: shared && preferred,
          // Fechada até a pessoa escolher: a busca precisa do token já guardado.
          repositories: repos === "all" ? ALL_REPOS : repos === "same" && listed ? listed : NO_REPOS,
          ...(confirm && { confirm }),
        },
        team?.id
      ),
    onSuccess: async (c) => {
      setToken("")
      await queryClient.invalidateQueries({ queryKey: queryKeys.connections })
      toast.success(`Conectado como @${c.username}`)
      if (repos === "only") onChooseRepos(c.id)
      onDone()
    },
    onError: (err) => {
      if (err instanceof ApiError && err.code === "personal_account") {
        setPersonal(err.message)
        return
      }
      toastError("Não foi possível conectar")(err)
    },
  })
  const nameField = (
    <NameField
      id="connection-name"
      ofTeam={!!team}
      value={name}
      onChange={setName}
      help="Como ela aparece nas escolhas. Em branco, usuário em servidor."
    />
  )
  return (
    <form
      className="max-w-md"
      aria-label={copy ? `Duplicar ${copy.from}` : team ? "Cadastrar conta do time" : "Conectar conta"}
      onSubmit={(e) => {
        e.preventDefault()
        if (token.trim() && !connect.isPending) connect.mutate(false)
      }}
    >
      <FieldGroup>
        {copy && nameField}
        <Field>
          <FieldLabel htmlFor="connection-provider">Servidor</FieldLabel>
          <OptionSelect
            id="connection-provider"
            options={PROVIDERS}
            value={provider}
            onChange={(v) => setProvider(v as ScmProvider)}
            // Aberto por um botão que sai da tela: o foco segue para cá.
            autoFocus={(another || !!team) && !copy}
          />
        </Field>
        <AddressField
          id="connection-url"
          placeholder={suggested}
          value={baseUrl}
          onChange={setBaseUrl}
          help="Só mude se a sua empresa hospeda o próprio servidor."
        />
        <TokenField
          id="connection-token"
          label={team ? "Token de acesso da conta do time" : "Token de acesso pessoal"}
          provider={provider}
          value={token}
          onChange={setToken}
          help={TOKENS[provider].help}
        />
        {(!team || team.anyRepo) && (
          <Field>
            <FieldLabel htmlFor="connection-repos">Repositórios em que os agentes trabalham</FieldLabel>
            <OptionSelect
              id="connection-repos"
              options={[
                { value: "all", label: ALL_LABEL },
                ...(canRepeat ? [{ value: "same", label: `Os mesmos de ${copy.from}` }] : []),
                { value: "only", label: "Só os que eu escolher" },
              ]}
              value={repos}
              onChange={setRepos}
            />
            {repos === "only" && (
              <FieldDescription>Você escolhe assim que conectar. Até lá, nenhum é liberado.</FieldDescription>
            )}
          </Field>
        )}
        {another && (
          <>
            {!copy && nameField}
            <ScopesField id="connection-scopes" value={scopes} onChange={setScopes} />
          </>
        )}
        {shared && <DefaultField id="connection-default" checked={preferred} onChange={setPreferred} />}
        {team && (
          <div className="flex flex-col gap-2">
            <TeamReach people={team.people} />
            <p className="max-w-[65ch] text-sm text-muted-foreground">
              Use um usuário só do time, com o papel mínimo de escrita. Você escolhe os repositórios assim que salvar.
            </p>
          </div>
        )}
        <FormActions
          label={team ? "Cadastrar conta" : "Conectar"}
          disabled={!token.trim() || connect.isPending}
          pending={connect.isPending}
          onCancel={another || team ? onDone : undefined}
        />
      </FieldGroup>
      <ConfirmIdentity
        title="Usar a conta de uma pessoa no time?"
        message={personal}
        action="Cadastrar assim mesmo"
        onCancel={() => setPersonal("")}
        onConfirm={() => {
          setPersonal("")
          connect.mutate(true)
        }}
      >
        Tudo o que o time publicar sai com o nome dela no servidor. Prefira um usuário criado só para isso.
      </ConfirmIdentity>
    </form>
  )
}

interface EditConnectionFormProps extends Omit<NewConnectionFormProps, "copy"> {
  connection: Connection
}

/** Muda uma conta sem perder quem a usa, inclusive o token. */
export function EditConnectionForm({ connection: c, accounts, onChooseRepos, onDone }: EditConnectionFormProps) {
  const queryClient = useQueryClient()
  const [baseUrl, setBaseUrl] = useState(c.baseUrl)
  const [token, setToken] = useState("")
  const [name, setName] = useState(c.name)
  const [scopes, setScopes] = useState(c.scopes.join(", "))
  const [preferred, setPreferred] = useState(false)
  // O que a plataforma respondeu quando a conta passaria a ser de outro usuário ou servidor.
  const [identity, setIdentity] = useState("")
  const moved = baseUrl.trim() !== c.baseUrl
  // A lista é do servidor antigo: no novo, começa vazia.
  const emptied = !c.repositories.all && hostOf(baseUrl.trim()) !== hostOf(c.baseUrl)
  const shared = connectionsAt(accounts, c.baseUrl).length > 1
  const id = (field: string) => `${c.id}-${field}`

  const save = useMutation({
    mutationFn: (confirm: boolean) =>
      api.updateConnection(
        c.id,
        {
          name: name.trim(),
          scopes: parseScopes(scopes),
          ...(moved && { baseUrl: baseUrl.trim() }),
          ...(token.trim() && { token: token.trim() }),
          ...(preferred && { default: true }),
          ...(emptied && { repositories: { ...NO_REPOS, previous: c.repositories } }),
          ...(confirm && { confirm }),
        },
        c.teamId
      ),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.connections })
      toast.success("Conta alterada")
      if (emptied) onChooseRepos(c.id)
      onDone()
    },
    onError: (err) => {
      if (err instanceof ApiError && (err.code === "identity_change" || err.code === "personal_account")) {
        setIdentity(err.message)
        return
      }
      toastError("Não foi possível salvar a conta")(err)
    },
  })
  const ready = !!name.trim() && !!baseUrl.trim() && (!moved || !!token.trim())
  return (
    <form
      className="max-w-md"
      aria-label={`Editar ${c.name}`}
      onSubmit={(e) => {
        e.preventDefault()
        if (ready && !save.isPending) save.mutate(false)
      }}
    >
      <FieldGroup>
        <NameField ofTeam={!!c.teamId} id={id("name")} value={name} onChange={setName} autoFocus />
        <AddressField
          id={id("url")}
          value={baseUrl}
          onChange={setBaseUrl}
          help={
            moved
              ? "O token atual não é enviado a outro endereço: informe o do servidor novo." +
                (emptied
                  ? " A lista de repositórios é do servidor antigo: você escolhe os novos depois de salvar."
                  : "")
              : undefined
          }
        />
        <TokenField
          id={id("token")}
          label={moved ? "Token do servidor novo" : "Novo token (opcional)"}
          provider={c.provider}
          value={token}
          onChange={setToken}
          help={
            moved
              ? TOKENS[c.provider].help
              : "Em branco, o atual continua. Trocar o token não mexe nas sandboxes nem nos gatilhos que usam a conta."
          }
        />
        <ScopesField id={id("scopes")} value={scopes} onChange={setScopes} />
        {shared && !c.default && <DefaultField id={id("default")} checked={preferred} onChange={setPreferred} />}
        <FormActions label="Salvar" disabled={!ready || save.isPending} pending={save.isPending} onCancel={onDone} />
      </FieldGroup>
      <ConfirmIdentity
        title="Esta conta passa a ser outra?"
        message={identity}
        action="Trocar a identidade"
        onCancel={() => setIdentity("")}
        onConfirm={() => {
          setIdentity("")
          save.mutate(true)
        }}
      >
        {c.teamId ? "As sandboxes do time que a usam" : "As sandboxes e os gatilhos que a usam"} passam a agir com a
        identidade nova. Para manter os dois, cancele e conecte outra conta.
      </ConfirmIdentity>
    </form>
  )
}

/** Pede a confirmação de com o nome de quem os agentes passam a agir. */
function ConfirmIdentity({
  title,
  message,
  action,
  onCancel,
  onConfirm,
  children,
}: {
  title: string
  /** O que a plataforma respondeu; vazio, nada a confirmar. */
  message: string
  action: string
  onCancel: () => void
  onConfirm: () => void
  children: ReactNode
}) {
  return (
    <AlertDialog open={message !== ""} onOpenChange={(open) => !open && onCancel()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>
            <span className="first-letter:uppercase">{message.replace(/\.$/, "")}</span>. {children}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancelar</AlertDialogCancel>
          <AlertDialogAction onClick={onConfirm}>{action}</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

interface TextFieldProps {
  id: string
  value: string
  onChange: (value: string) => void
  help?: ReactNode
}

function NameField({
  id,
  value,
  onChange,
  help,
  ofTeam,
  autoFocus,
}: TextFieldProps & { ofTeam: boolean; autoFocus?: boolean }) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>Nome</FieldLabel>
      <Input
        id={id}
        maxLength={80}
        placeholder={ofTeam ? "Robô do time" : "Trabalho"}
        autoComplete="off"
        autoFocus={autoFocus}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      {help && <FieldDescription>{help}</FieldDescription>}
    </Field>
  )
}

function AddressField({ id, value, onChange, help, placeholder }: TextFieldProps & { placeholder?: string }) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>Endereço</FieldLabel>
      <Input
        id={id}
        className="font-mono"
        inputMode="url"
        autoCapitalize="none"
        spellCheck={false}
        placeholder={placeholder}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      {help && <FieldDescription>{help}</FieldDescription>}
    </Field>
  )
}

function TokenField({
  id,
  label,
  provider,
  value,
  onChange,
  help,
}: TextFieldProps & { label: string; provider: ScmProvider }) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        type="password"
        // "off" não impede o navegador de pôr a senha de login aqui; "new-password" impede.
        autoComplete="new-password"
        data-1p-ignore
        data-lpignore="true"
        className="font-mono"
        placeholder={TOKENS[provider].placeholder}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <FieldDescription>{help}</FieldDescription>
    </Field>
  )
}

function ScopesField({ id, value, onChange }: TextFieldProps) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>Preferida em (opcional)</FieldLabel>
      <Input
        id={id}
        className="font-mono"
        placeholder="acme, acme/web"
        autoCapitalize="none"
        spellCheck={false}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <FieldDescription>
        Grupos ou organizações em que ela é escolhida sozinha, separados por vírgula. Não limita onde ela é usada: isso
        fica em Repositórios.
      </FieldDescription>
    </Field>
  )
}

function DefaultField({
  id,
  checked,
  onChange,
}: {
  id: string
  checked: boolean
  onChange: (checked: boolean) => void
}) {
  return (
    <Field orientation="horizontal">
      <Checkbox id={id} checked={checked} onCheckedChange={onChange} aria-describedby={`${id}-help`} />
      <FieldContent>
        <FieldLabel htmlFor={id}>Usar como padrão neste servidor</FieldLabel>
        <FieldDescription id={`${id}-help`}>
          Vale nos repositórios fora dos grupos preferidos das outras. O que já existe segue com a conta que tem.
        </FieldDescription>
      </FieldContent>
    </Field>
  )
}

function FormActions({
  label,
  disabled,
  pending,
  onCancel,
}: {
  label: string
  disabled: boolean
  pending: boolean
  onCancel?: () => void
}) {
  return (
    <div className="flex gap-2">
      <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={disabled}>
        {pending && <Spinner data-icon="inline-start" />}
        {label}
      </Button>
      {onCancel && (
        <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onCancel}>
          Cancelar
        </Button>
      )}
    </div>
  )
}
