import { useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { appAt, useAuthorize } from "@/features/connections/authorization"
import { TeamReach } from "@/features/connections/team-reach"
import { connectionsAt } from "@/features/connections/use-connections"
import { api, type AppOption } from "@/lib/api"
import { ApiError, type Connection } from "@/lib/api/types"
import { queryKeys } from "@/lib/query-keys"
import { ALL_REPOS, NO_REPOS } from "@/lib/repo-rule"
import { hostOf, parseScopes, SCM, type ScmProvider } from "@/lib/scm"
import { toastError } from "@/lib/toast-error"
import type { ConnectionDraft } from "../duplicate/drafts"
import { AppAccess, AuthorizeButton } from "./connect-with-app"
import { LoadError } from "../load-error"
import { ConfirmIdentity } from "./confirm-identity"
import { ALL_LABEL } from "./connection-repos"
import { InstallationFields, InstallationForm, useInstallation, useTeamApp } from "./installation"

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

/** O robô de um time no GitLab já tem token próprio: o de projeto ou de grupo. */
const TEAM_TOKEN_HELP: Record<ScmProvider, ReactNode> = {
  gitlab: (
    <>
      Use um token de acesso de projeto ou de grupo, com o papel Developer e o escopo{" "}
      <code className="font-mono">api</code>: ele já é um robô, com validade própria. Crie em Configurações → Tokens de
      acesso, no projeto ou no grupo. Onde ele não existe, use o token de um usuário só do time.
    </>
  ),
  github: TOKENS.github.help,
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
  const options = useConnectionOptions()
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
  const [byToken, setByToken] = useState(false)
  const suggested = options.data?.items.find((s) => s.provider === provider)?.baseUrl ?? ""
  // A conta de um time é um robô: entra pelo GitHub App instalado ou por token.
  const robot = useTeamApp(team?.id, provider, baseUrl.trim() || suggested)
  const installing = useInstallation(team?.id ?? "", byToken ? undefined : robot.app)
  const byInstallation = !!installing.app
  // Sem saber do App, a pessoa tenta de novo ou escolhe o token: ele não entra em silêncio.
  const unknownApp = !byToken && robot.error
  const app = team ? undefined : appAt(options.data, provider, baseUrl.trim() || suggested)
  const tokensOff = !team && !!options.data?.tokensOff
  const withApp = tokensOff || !byToken ? app : undefined
  const another = accounts.length > 0
  const shared = connectionsAt(accounts, baseUrl.trim() || suggested).length > 0
  // A lista do original é do servidor dele: em outro, a pessoa escolhe de novo.
  const sameServer = !!copy && hostOf(baseUrl.trim() || suggested) === hostOf(copy.draft.baseUrl)
  const canRepeat = sameServer && !!listed && !listed.all && listed.only.length > 0
  const repos = reposChoice === "same" && !canRepeat ? "only" : reposChoice

  const described = {
    name: name.trim() || undefined,
    scopes: parseScopes(scopes),
    default: shared && preferred,
    // Fechada até a pessoa escolher: a busca precisa da conta já conectada.
    repositories: repos === "all" ? ALL_REPOS : repos === "same" && listed ? listed : NO_REPOS,
  }
  const authorize = useAuthorize()
  const connect = useMutation({
    mutationFn: (confirm: boolean) => {
      if (team && byInstallation) {
        return api.installTeamAccount(team.id, {
          ...installing.choice,
          ...described,
          repositories: { all: false, only: installing.only },
        })
      }
      return api.createConnection(
        {
          provider,
          token: token.trim(),
          baseUrl: baseUrl.trim() || undefined,
          ...described,
          ...(confirm && { confirm }),
        },
        team?.id
      )
    },
    onSuccess: async (c) => {
      setToken("")
      await queryClient.invalidateQueries({ queryKey: queryKeys.connections })
      toast.success(`Conectado como @${c.username}`)
      if (repos === "only" && !byInstallation) onChooseRepos(c.id)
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
  const pending = connect.isPending || authorize.isPending
  const ready =
    !pending &&
    (byInstallation
      ? installing.ready
      : !!withApp || (!tokensOff && !robot.pending && !unknownApp && token.trim() !== ""))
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
        if (!ready) return
        if (withApp) authorize.mutate({ appId: withApp.id, ...described })
        else connect.mutate(false)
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
        {byInstallation ? (
          <>
            <InstallationFields id="connection-app" installing={installing} retry={robot.retry} />
            <div>
              <SwitchAccess onClick={() => setByToken(true)}>Usar um token no lugar do App</SwitchAccess>
            </div>
          </>
        ) : (!team && options.isPending) || robot.pending ? (
          <Skeleton className="h-20 w-full" />
        ) : unknownApp ? (
          <div className="flex flex-col items-start gap-1">
            <LoadError what="as instalações do App" error={unknownApp} onRetry={robot.retry} />
            <SwitchAccess onClick={() => setByToken(true)}>Usar um token no lugar do App</SwitchAccess>
          </div>
        ) : withApp ? (
          <div className="flex flex-col items-start gap-1">
            <AppAccess app={withApp} />
            {!tokensOff && <SwitchAccess onClick={() => setByToken(true)}>Usar um token pessoal</SwitchAccess>}
          </div>
        ) : tokensOff ? (
          <NoAccess provider={provider} apps={options.data?.apps ?? []} />
        ) : (
          <div className="flex flex-col items-start gap-1">
            <TokenField
              id="connection-token"
              label={team ? "Token de acesso da conta do time" : "Token de acesso pessoal"}
              provider={provider}
              value={token}
              onChange={setToken}
              help={team ? TEAM_TOKEN_HELP[provider] : TOKENS[provider].help}
            />
            {(robot.app || robot.error) && (
              <SwitchAccess onClick={() => setByToken(false)}>Usar o GitHub App instalado</SwitchAccess>
            )}
            {app && (
              <SwitchAccess onClick={() => setByToken(false)}>
                Autorizar no {SCM[provider].name}, sem token
              </SwitchAccess>
            )}
          </div>
        )}
        {!byInstallation && (!team || team.anyRepo) && (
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
              {byInstallation
                ? "O que os agentes publicam sai com o nome do App e diz a pedido de quem foi."
                : "Use um usuário só do time, com o papel mínimo de escrita. Você escolhe os repositórios assim que salvar."}
            </p>
          </div>
        )}
        <FormActions
          label={team ? "Cadastrar conta" : withApp ? `Conectar no ${SCM[provider].name}` : "Conectar"}
          disabled={!ready}
          pending={pending}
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
  const options = useConnectionOptions()
  const app = c.teamId ? undefined : appAt(options.data, c.provider, c.baseUrl)
  const tokensOff = !c.teamId && !!options.data?.tokensOff
  const oauth = c.auth === "oauth"
  const installed = c.auth === "installation"
  // Numa conta sem token, um só entra se a pessoa pedir.
  const [byToken, setByToken] = useState(false)
  const withToken = !tokensOff && (byToken || !(oauth || installed) || (oauth && !!options.data && !app))
  const authorize = useAuthorize()
  const robot = useTeamApp(c.teamId, c.provider, c.baseUrl)
  const [installing, setInstalling] = useState(false)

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
  if (installing) return <InstallationForm connection={c} onDone={onDone} />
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
        {withToken && (
          <>
            <AddressField
              id={id("url")}
              value={baseUrl}
              onChange={setBaseUrl}
              help={
                moved
                  ? "O acesso atual não vale em outro endereço: informe um token do servidor novo." +
                    (emptied
                      ? " A lista de repositórios é do servidor antigo: você escolhe os novos depois de salvar."
                      : "")
                  : undefined
              }
            />
            <TokenField
              id={id("token")}
              label={
                moved
                  ? "Token do servidor novo"
                  : oauth
                    ? "Token no lugar da autorização"
                    : installed
                      ? "Token no lugar do App"
                      : "Novo token (opcional)"
              }
              provider={c.provider}
              value={token}
              onChange={setToken}
              help={
                moved
                  ? TOKENS[c.provider].help
                  : `Em branco, ${oauth ? "a autorização continua" : installed ? "o App continua" : "o atual continua"}. Trocar o acesso não mexe nas sandboxes nem nos gatilhos que usam a conta.`
              }
            />
          </>
        )}
        {app && !moved && (
          <Field>
            <p className="text-sm font-medium">
              {oauth ? "Autorização no" : "Trocar o token pela autorização no"} {SCM[c.provider].name}
            </p>
            <AppAccess app={app} />
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
              <AuthorizeButton
                variant="outline"
                provider={c.provider}
                label={oauth ? "Autorizar de novo" : `Autorizar no ${SCM[c.provider].name}`}
                pending={authorize.isPending}
                onClick={() => authorize.mutate({ connectionId: c.id })}
              />
              {oauth && !withToken && !tokensOff && (
                <SwitchAccess onClick={() => setByToken(true)}>Usar um token pessoal</SwitchAccess>
              )}
            </div>
            <FieldDescription>
              A conta continua a mesma: sandboxes, gatilhos e repositórios não mudam. O que você mudou acima e não
              salvou se perde.
            </FieldDescription>
          </Field>
        )}
        {robot.error && !installed && !moved && (
          <LoadError what="as instalações do App" error={robot.error} onRetry={robot.retry} />
        )}
        {(installed || robot.app) && !moved && (
          <Field>
            <p className="text-sm font-medium">
              {installed ? "GitHub App instalado" : "Trocar o token pelo GitHub App instalado"}
            </p>
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="pointer-coarse:h-11"
                onClick={() => setInstalling(true)}
              >
                {installed ? "Trocar ou confirmar a instalação" : "Usar o App instalado"}
              </Button>
              {installed && !withToken && (
                <SwitchAccess onClick={() => setByToken(true)}>Usar um token no lugar do App</SwitchAccess>
              )}
            </div>
            <FieldDescription>
              A conta continua a mesma: sandboxes e gatilhos não mudam. O que você mudou acima e não salvou se perde.
            </FieldDescription>
          </Field>
        )}
        {tokensOff && options.data && !app && <NoAccess provider={c.provider} apps={options.data.apps} />}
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

function useConnectionOptions() {
  return useQuery({ queryKey: queryKeys.connectionOptions, queryFn: () => api.getConnectionOptions() })
}

function SwitchAccess({ onClick, children }: { onClick: () => void; children: ReactNode }) {
  return (
    <Button type="button" variant="link" size="sm" className="px-0 pointer-coarse:h-11" onClick={onClick}>
      {children}
    </Button>
  )
}

/** A organização não aceita token, e o servidor escolhido não tem outra forma. */
function NoAccess({ provider, apps }: { provider: ScmProvider; apps: AppOption[] }) {
  const hosts = apps.map((a) => `${SCM[a.provider].name} em ${hostOf(a.baseUrl)}`)
  return (
    <p role="status" className="text-sm">
      A organização não aceita token pessoal novo, e este servidor {SCM[provider].name} ainda não tem uma aplicação
      cadastrada.{" "}
      {hosts.length > 0 ? `Dá para conectar em ${hosts.join(", ")}.` : "Peça a quem administra a plataforma."}
    </p>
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
