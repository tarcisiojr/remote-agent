import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PencilIcon, PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { api, type CodeApp } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { hostOf, SCM, type ScmProvider } from "@/lib/scm"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { CopyRow } from "./copy-row"
import { LoadError } from "./load-error"
import { TextField } from "./login-providers-block"
import { SettingsGroupBlock } from "./settings-section"

const PROVIDERS = [
  { value: "gitlab", label: SCM.gitlab.name },
  { value: "github", label: `${SCM.github.name} (GitHub App)` },
] as const

const where = (a: Pick<CodeApp, "provider" | "baseUrl">) => `${SCM[a.provider].name} em ${hostOf(a.baseUrl)}`

const using = (accounts: number) =>
  accounts === 0
    ? "Nenhuma conta conectada por ela"
    : accounts === 1
      ? "1 conta conectada por ela"
      : `${accounts} contas conectadas por ela`

/** As aplicações com que as pessoas conectam contas de código sem colar um token. */
export function CodeAppsBlock() {
  const queryClient = useQueryClient()
  const apps = useQuery({ queryKey: queryKeys.codeApps, queryFn: () => api.listCodeApps() })
  const [editing, setEditing] = useState<string | null>(null) // ID, "new" ou nada
  const close = () => setEditing(null)
  const refresh = () =>
    Promise.all(
      [queryKeys.codeApps, queryKeys.connectionOptions, queryKeys.connections].map((queryKey) =>
        queryClient.invalidateQueries({ queryKey })
      )
    )
  const remove = useMutation({
    mutationFn: (app: CodeApp) => api.deleteCodeApp(app.id),
    onSuccess: refresh,
    onError: toastError("Não foi possível apagar a aplicação"),
  })
  return (
    <SettingsGroupBlock
      title="Aplicações dos servidores de código"
      action={
        apps.data &&
        editing !== "new" && (
          <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setEditing("new")}>
            <PlusIcon data-icon="inline-start" />
            Cadastrar aplicação
          </Button>
        )
      }
    >
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Com a aplicação de um servidor, as pessoas conectam a conta de código autorizando na página dele, sem criar nem
        colar um token. Sem ela, tudo segue por token pessoal. No GitHub, com a chave privada, os times também usam o
        App instalado como robô.
      </p>
      {apps.isPending && <Skeleton className="h-12 w-full" />}
      {apps.isError && <LoadError what="as aplicações" error={apps.error} onRetry={() => void apps.refetch()} />}
      {apps.data && editing === "new" && (
        <AppForm callbackUrl={apps.data.callbackUrl} onSaved={refresh} onClose={close} />
      )}
      {apps.data && apps.data.items.length > 0 && (
        <ul className="flex flex-col divide-y divide-border border-y border-border">
          {apps.data.items.map((a) => (
            <li key={a.id} className="py-2.5">
              {editing === a.id ? (
                <AppForm app={a} callbackUrl={apps.data.callbackUrl} onSaved={refresh} onClose={close} />
              ) : (
                <div className="flex items-center gap-3">
                  <div className="flex min-w-0 flex-1 flex-col">
                    <span className="truncate text-sm font-medium">{where(a)}</span>
                    <span className="text-xs wrap-anywhere text-muted-foreground">
                      {using(a.accounts)} · <span className="font-mono">{a.slug || a.clientId}</span>
                      {a.hasKey && " · times podem usar o App instalado"}
                    </span>
                  </div>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    className="pointer-coarse:size-11"
                    aria-label={`Editar a aplicação do ${where(a)}`}
                    title="Editar"
                    onClick={() => setEditing(a.id)}
                  >
                    <PencilIcon />
                  </Button>
                  <ConfirmDeleteButton
                    className=""
                    label={`Apagar a aplicação do ${where(a)}`}
                    disabled={remove.isPending}
                    title={`Apagar a aplicação do ${where(a)}?`}
                    description={
                      a.accounts === 0
                        ? "Ninguém mais conecta uma conta por ela, e nenhum time a usa como robô."
                        : `${using(a.accounts)}. ${a.accounts === 1 ? "Ela para de funcionar até o dono" : "Elas param de funcionar até cada dono"} conectar de novo, e o aviso aparece no sino ${a.accounts === 1 ? "dele" : "de cada um"}. O acesso que já foi dado só acaba quando vencer: para cortá-lo já, apague também a aplicação no servidor.`
                    }
                    confirmLabel="Apagar aplicação"
                    onConfirm={() => remove.mutate(a)}
                  />
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
    </SettingsGroupBlock>
  )
}

function AppForm({
  app,
  callbackUrl,
  onSaved,
  onClose,
}: {
  app?: CodeApp
  callbackUrl: string
  onSaved: () => Promise<unknown>
  onClose: () => void
}) {
  const [provider, setProvider] = useState<ScmProvider>(app?.provider ?? "gitlab")
  const [baseUrl, setBaseUrl] = useState("")
  const [clientId, setClientId] = useState("")
  const [clientSecret, setClientSecret] = useState("")
  const [slug, setSlug] = useState(app?.slug ?? "")
  const [privateKey, setPrivateKey] = useState("")
  const github = provider === "github"
  // O endereço que a instalação usa nem sempre é o público, e a aplicação não muda de servidor depois.
  const servers = useQuery({ queryKey: queryKeys.connectionOptions, queryFn: () => api.getConnectionOptions() })
  const address = baseUrl.trim() || (servers.data?.items.find((s) => s.provider === provider)?.baseUrl ?? "")
  const save = useMutation({
    mutationFn: () => {
      const secret = clientSecret.trim()
      const key = github ? privateKey.trim() : ""
      // Com a chave, quem diz o nome do App é o GitHub.
      const name = github && !key && !app?.hasKey ? slug.trim() : undefined
      return app
        ? api.updateCodeApp(app.id, {
            ...(secret && { clientSecret: secret }),
            ...(key && { privateKey: key }),
            ...(name !== undefined && name !== (app.slug ?? "") && { slug: name }),
          })
        : api.createCodeApp({
            provider,
            baseUrl: address,
            clientId: clientId.trim(),
            clientSecret: secret,
            slug: name || undefined,
            ...(key && { privateKey: key }),
          })
    },
    onSuccess: async (saved) => {
      toast.success(`Aplicação do ${where(saved)} salva`)
      onClose()
      await onSaved()
    },
    onError: toastError("Não foi possível salvar a aplicação"),
  })
  const changed = clientSecret.trim() !== "" || privateKey.trim() !== "" || slug.trim() !== (app?.slug ?? "")
  const ready = app ? changed : address !== "" && clientId.trim() !== "" && clientSecret.trim() !== ""
  return (
    <form
      className="max-w-xl py-1"
      aria-label={app ? `Editar a aplicação do ${where(app)}` : "Cadastrar aplicação"}
      onSubmit={(e) => {
        e.preventDefault()
        if (ready && !save.isPending) save.mutate()
      }}
    >
      <FieldGroup>
        {app ? (
          <p className="text-sm">
            {where(app)}, id <span className="font-mono wrap-anywhere">{app.clientId}</span>. O servidor e o id não
            mudam: os acessos das contas são desta aplicação.
          </p>
        ) : (
          <>
            <Field>
              <FieldLabel htmlFor="code-app-provider">Servidor</FieldLabel>
              <OptionSelect
                id="code-app-provider"
                options={PROVIDERS}
                value={provider}
                onChange={(v) => setProvider(v as ScmProvider)}
                autoFocus
              />
            </Field>
            <TextField
              id="code-app-url"
              label="Endereço"
              mono
              placeholder={address}
              help="Vazio, vale o endereço mostrado. Depois de salvar, ele não muda."
              value={baseUrl}
              onChange={setBaseUrl}
            />
          </>
        )}
        <div className="flex flex-col gap-2 text-sm text-muted-foreground">
          {github ? (
            <p>
              No GitHub, crie um GitHub App com este Callback URL e com <em>Expire user authorization tokens</em>{" "}
              ligado. Em Repository permissions, dê leitura e escrita em <code className="font-mono">Contents</code>,{" "}
              <code className="font-mono">Pull requests</code>, <code className="font-mono">Issues</code> e{" "}
              <code className="font-mono">Workflows</code>. Para mover cartões, dê também{" "}
              <code className="font-mono">Projects</code> em Organization permissions; para corrigir o CI, leitura em{" "}
              <code className="font-mono">Actions</code>.
            </p>
          ) : (
            <p>
              No GitLab, crie uma aplicação confidencial com este Redirect URI e os escopos{" "}
              <code className="font-mono">api</code> e <code className="font-mono">write_repository</code>.
            </p>
          )}
          <CopyRow label="Retorno" value={callbackUrl} />
        </div>
        {!app && (
          <TextField
            id="code-app-client"
            label={github ? "Client ID" : "Application ID"}
            mono
            value={clientId}
            onChange={setClientId}
          />
        )}
        <TextField
          id="code-app-secret"
          label={github ? "Client secret" : "Secret"}
          type="password"
          mono
          placeholder={app ? "Deixe vazio para manter o atual" : undefined}
          value={clientSecret}
          onChange={setClientSecret}
        />
        {github && (
          <Field>
            <FieldLabel htmlFor="code-app-key">Chave privada{!app?.hasKey && " (opcional)"}</FieldLabel>
            <Textarea
              id="code-app-key"
              aria-describedby="code-app-key-help"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              rows={3}
              className="max-h-40 font-mono text-xs"
              placeholder={app?.hasKey ? "Deixe vazio para manter a atual" : "-----BEGIN RSA PRIVATE KEY-----"}
              value={privateKey}
              onChange={(e) => setPrivateKey(e.target.value)}
            />
            <FieldDescription id="code-app-key-help">
              Cole o arquivo <code className="font-mono">.pem</code> gerado em Private keys, na página do App. Com ela,
              um time usa o App instalado como robô, com acesso de cerca de uma hora a um repositório por vez. Ela fica
              no cofre e não aparece de novo.
            </FieldDescription>
          </Field>
        )}
        {github && !app?.hasKey && !privateKey.trim() && (
          <TextField
            id="code-app-slug"
            label="Nome do App no endereço (opcional)"
            mono
            placeholder="acme-agentes"
            help="O fim do endereço público do App. Com ele, a tela mostra às pessoas onde instalá-lo nos repositórios."
            value={slug}
            onChange={setSlug}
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
