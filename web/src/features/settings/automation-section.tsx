import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ExternalLinkIcon, PencilIcon, PlusIcon, UnplugIcon, WebhookIcon } from "lucide-react"
import { toast } from "sonner"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { Textarea } from "@/components/ui/textarea"
import { AUTO_BLUEPRINT, blueprintItems, describeBlueprint } from "@/lib/blueprint-choice"
import { usePages } from "@/lib/use-pages"
import { api, type Task, type Trigger, type TriggerListen } from "@/lib/api"
import { parseUsernames, repoProvider, SCM, type ScmProvider } from "@/lib/scm"
import { authHeader, curlExample, DATADOG_PAYLOAD, isTool, sourceName, type ToolSource } from "@/lib/trigger-source"
import { formatRelative } from "@/lib/session-status"
import { validateRepoUrl } from "../sandboxes/new-sandbox-popover"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { CopyRow } from "./copy-row"
import { DEFAULT_MENTION } from "./listen"
import { ListenEditor, ListenField } from "./listen-field"
import { LoadError } from "./load-error"
import { LoadMore } from "./load-more"
import { PERMISSION_MODES } from "./permission-modes"
import { SchedulesBlock } from "./schedules-block"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"

export /** De onde vêm os eventos; o servidor do repositório sai da própria URL. */
const SOURCES = [
  { value: "repo", label: "GitLab ou GitHub" },
  { value: "grafana", label: "Grafana" },
  { value: "datadog", label: "Datadog" },
  { value: "custom", label: "Outra ferramenta" },
] as const

const TASK_STATE: Record<Task["state"], { label: string; variant: "default" | "secondary" | "destructive" }> = {
  starting: { label: "preparando", variant: "secondary" },
  running: { label: "trabalhando", variant: "default" },
  failed: { label: "falhou", variant: "destructive" },
  stopped: { label: "sandbox apagada", variant: "secondary" },
  done: { label: "concluída", variant: "secondary" },
}

/**
 * Agentes autônomos: uma issue com a label do gatilho, ou o evento de uma
 * ferramenta, abre uma sandbox; comentários na issue ou no MR continuam o trabalho.
 */
export function AutomationSection({
  onOpenSession,
  onOpenScm,
}: {
  onOpenSession: (sandboxId: string, session: string) => void
  onOpenScm: (provider: ScmProvider) => void
}) {
  const accounts = useScmAccounts()
  return (
    <SettingsSection
      id="automation"
      title="Automação"
      description={
        <>
          Uma issue com a label do gatilho, ou um alerta do Grafana, do Datadog e de outras ferramentas, abre uma
          sandbox, e o agente trabalha sozinho. Para falar com ele, comente na issue ou no MR que ele abrir: mesmo que a
          sessão tenha terminado, o trabalho continua. Para o que se repete, agende uma tarefa.
        </>
      }
    >
      {accounts.gitlab === false && accounts.github === false && (
        <Alert>
          <UnplugIcon />
          <AlertTitle>Conecte o GitLab ou o GitHub primeiro</AlertTitle>
          <AlertDescription className="flex flex-col items-start gap-2 [&_p]:mb-0">
            <p>Sem a sua conta, o agente não consegue enviar o branch nem abrir o MR ou PR.</p>
            <div className="flex flex-wrap gap-2">
              {(["gitlab", "github"] as const).map((provider) => (
                <Button
                  key={provider}
                  variant="outline"
                  size="sm"
                  className="pointer-coarse:h-11"
                  onClick={() => onOpenScm(provider)}
                >
                  Conectar {SCM[provider].name}
                </Button>
              ))}
            </div>
          </AlertDescription>
        </Alert>
      )}
      <Triggers />
      <SchedulesBlock />
      <TaskList onOpenSession={onOpenSession} />
    </SettingsSection>
  )
}

/** Contas conectadas; undefined enquanto não se sabe. */
function useScmAccounts(): Record<ScmProvider, boolean | undefined> & {
  githubURL?: string
} {
  const gitlab = useQuery({
    queryKey: ["gitlab"],
    queryFn: () => api.getGitLab(),
  })
  const github = useQuery({
    queryKey: ["github"],
    queryFn: () => api.getGitHub(),
  })
  return {
    gitlab: gitlab.data?.configured,
    github: github.data?.configured,
    githubURL: github.data?.baseUrl,
  }
}

/** Lista de gatilhos; o formulário só aparece quando alguém vai criar um. */
function Triggers() {
  const [creating, setCreating] = useState(false)
  const [created, setCreated] = useState<Trigger | null>(null)
  return (
    <SettingsGroupBlock
      title="Gatilhos"
      action={
        !creating &&
        !created && (
          <Button size="sm" className="pointer-coarse:h-11" onClick={() => setCreating(true)}>
            <PlusIcon data-icon="inline-start" />
            Novo gatilho
          </Button>
        )
      }
    >
      {creating && (
        <NewTriggerForm
          onCancel={() => setCreating(false)}
          onCreated={(t) => {
            setCreating(false)
            setCreated(t)
          }}
        />
      )}
      {created && <WebhookInstructions trigger={created} onDone={() => setCreated(null)} />}
      <TriggerList showEmpty={!creating && !created} />
    </SettingsGroupBlock>
  )
}

function NewTriggerForm({ onCancel, onCreated }: { onCancel: () => void; onCreated: (trigger: Trigger) => void }) {
  const queryClient = useQueryClient()
  const blueprints = useQuery({
    queryKey: ["blueprints"],
    queryFn: () => api.listBlueprints(),
  })
  const [source, setSource] = useState<ToolSource | "repo">("repo")
  const [name, setName] = useState("")
  const [repoUrl, setRepoUrl] = useState("")
  const [repoTouched, setRepoTouched] = useState(false)
  const [label, setLabel] = useState("agent")
  const [mode, setMode] = useState<string | null>("bypassPermissions")
  const [blueprint, setBlueprint] = useState(AUTO_BLUEPRINT)
  const [users, setUsers] = useState("")
  const [instructions, setInstructions] = useState("")
  const [listen, setListen] = useState<TriggerListen>("task")
  const [mention, setMention] = useState(DEFAULT_MENTION)
  const accounts = useScmAccounts()
  const provider = repoProvider(repoUrl.trim(), accounts.githubURL)
  const repoError = validateRepoUrl(repoUrl.trim())
  const shownRepoError = repoTouched ? repoError : null
  const tool = source === "repo" ? null : source
  const valid = !repoError && (tool ? !!name.trim() && (tool !== "custom" || !!instructions.trim()) : !!repoUrl)

  const create = useMutation({
    mutationFn: () =>
      api.createTrigger({
        ...(tool
          ? { source: tool, name: name.trim() }
          : { label: label.trim(), allowedUsers: parseUsernames(users), listen, mention: mention.trim() }),
        repoUrl: repoUrl.trim(),
        blueprint,
        permissionMode: mode ?? undefined,
        instructions,
      }),
    onSuccess: async (t) => {
      await queryClient.invalidateQueries({ queryKey: ["triggers"] })
      onCreated(t)
    },
    onError: (err) =>
      toast.error("Não foi possível criar o gatilho", {
        description: err.message,
      }),
  })

  const bpItems = blueprintItems(blueprints.data)
  const bpDescription = describeBlueprint(blueprint, blueprints.data)
  return (
    <form
      className="max-w-xl"
      aria-label="Novo gatilho"
      onSubmit={(e) => {
        e.preventDefault()
        if (valid) create.mutate()
      }}
    >
      <FieldGroup>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field>
            <FieldLabel htmlFor="trigger-source">Quem envia os eventos</FieldLabel>
            <Select items={[...SOURCES]} value={source} onValueChange={(v) => setSource(v as ToolSource | "repo")}>
              <SelectTrigger id="trigger-source" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {SOURCES.map((s) => (
                    <SelectItem key={s.value} value={s.value}>
                      {s.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
          {tool && (
            <Field>
              <FieldLabel htmlFor="trigger-name">Nome</FieldLabel>
              <Input
                id="trigger-name"
                maxLength={80}
                placeholder="Alertas de produção"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
          )}
        </div>
        <Field data-invalid={shownRepoError ? true : undefined}>
          <FieldLabel htmlFor="trigger-repo">{tool ? "Repositório (opcional)" : "Repositório"}</FieldLabel>
          <Input
            id="trigger-repo"
            className="font-mono"
            placeholder="https://github.com/grupo/projeto"
            value={repoUrl}
            onChange={(e) => setRepoUrl(e.target.value)}
            onBlur={() => setRepoTouched(true)}
            aria-invalid={shownRepoError ? true : undefined}
          />
          {shownRepoError && <FieldError>{shownRepoError}</FieldError>}
          {repoUrl && !repoError && accounts[provider] === false && (
            <FieldDescription>
              Sua conta do {SCM[provider].name} ainda não está conectada. O agente precisa dela para enviar o código.
            </FieldDescription>
          )}
          {tool && !repoUrl && (
            <FieldDescription>
              Com ele, o agente recebe o código e pode abrir um MR ou PR com a correção.
            </FieldDescription>
          )}
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          {!tool && (
            <Field>
              <FieldLabel htmlFor="trigger-label">Label que inicia a tarefa</FieldLabel>
              <Input id="trigger-label" value={label} onChange={(e) => setLabel(e.target.value)} />
            </Field>
          )}
          <Field>
            <FieldLabel htmlFor="trigger-blueprint">Blueprint</FieldLabel>
            <Select items={bpItems} value={blueprint} onValueChange={(v) => setBlueprint(v ?? AUTO_BLUEPRINT)}>
              <SelectTrigger id="trigger-blueprint" className="w-full">
                <SelectValue placeholder="Escolha" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {bpItems.map((i) => (
                    <SelectItem key={i.value} value={i.value}>
                      {i.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            {bpDescription && <FieldDescription>{bpDescription}</FieldDescription>}
          </Field>
          <Field className={tool ? undefined : "sm:col-span-2"}>
            <FieldLabel htmlFor="trigger-mode">Permissões do agente</FieldLabel>
            <Select items={[...PERMISSION_MODES]} value={mode} onValueChange={(v) => setMode(v as string | null)}>
              <SelectTrigger id="trigger-mode" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {PERMISSION_MODES.map((m) => (
                    <SelectItem key={m.value} value={m.value}>
                      {m.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
          {!tool && (
            <ListenField
              id="trigger-listen"
              className="sm:col-span-2"
              listen={listen}
              mention={mention}
              onListen={setListen}
              onMention={setMention}
            />
          )}
          <InstructionsField
            id="trigger-instructions"
            className="sm:col-span-2"
            tool={tool ?? undefined}
            value={instructions}
            onChange={setInstructions}
          />
          {!tool && (
            <AllowedUsersField
              id="trigger-users"
              className="sm:col-span-2"
              provider={provider}
              value={users}
              onChange={setUsers}
            />
          )}
        </div>
        <FieldDescription>
          A sandbox é isolada e só acessa os domínios liberados; o MR ou PR nasce como rascunho e espera revisão. Ao
          criar, você recebe a URL e o {!tool && provider === "github" ? "secret" : "token"} para colar{" "}
          {tool === "custom" ? "na ferramenta" : `no webhook do ${sourceName(tool ?? provider)}`}.
        </FieldDescription>
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!valid || create.isPending}>
            Criar gatilho
          </Button>
          <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onCancel}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}

function InstructionsField({
  id,
  className,
  tool,
  value,
  onChange,
}: {
  id: string
  className?: string
  tool?: ToolSource
  value: string
  onChange: (value: string) => void
}) {
  return (
    <Field className={className}>
      <FieldLabel htmlFor={id}>Instruções para o agente</FieldLabel>
      <Textarea
        id={id}
        className="max-h-80 min-h-24"
        maxLength={3000}
        placeholder={
          tool
            ? "Ex.: descubra a causa e corrija se for no código. Não mexa em infraestrutura."
            : "Ex.: analise a causa e responda na descrição do PR. Não mexa em migrações."
        }
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <FieldDescription>
        {tool === "custom"
          ? "Obrigatórias: diga o que o agente faz com cada evento. Ele recebe o conteúdo inteiro do webhook."
          : tool
            ? "Valem mais que os passos padrão: investigar a causa, corrigir se for no código e resumir."
            : "O que fazer ao receber uma issue. Valem mais que o texto dela e que os passos padrão: criar o branch, implementar, testar e abrir o MR ou PR."}
      </FieldDescription>
    </Field>
  )
}

/** Mostra o começo das instruções e deixa o dono mudar sem refazer o webhook. */
function InstructionsEditor({ trigger }: { trigger: Trigger }) {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [text, setText] = useState("")
  const save = useMutation({
    mutationFn: () => api.updateTrigger(trigger.id, { instructions: text }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["triggers"] })
      setOpen(false)
    },
    onError: (err) =>
      toast.error("Não foi possível salvar as instruções", {
        description: err.message,
      }),
  })
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (next) setText(trigger.instructions)
        setOpen(next)
      }}
    >
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="-ml-2 max-w-full justify-start px-2 font-sans font-normal text-muted-foreground pointer-coarse:h-11"
            aria-label={`Instruções do gatilho de ${triggerTitle(trigger)}`}
          >
            <PencilIcon data-icon="inline-start" />
            <span className="truncate">{trigger.instructions || "Adicionar instruções"}</span>
          </Button>
        }
      />
      <PopoverContent align="start" className="w-[28rem] max-w-[calc(100vw-2rem)]">
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate()
          }}
        >
          <InstructionsField
            id={`instructions-${trigger.id}`}
            tool={isTool(trigger.provider) ? trigger.provider : undefined}
            value={text}
            onChange={setText}
          />
          <Button type="submit" size="sm" className="self-start pointer-coarse:h-11" disabled={save.isPending}>
            Salvar
          </Button>
        </form>
      </PopoverContent>
    </Popover>
  )
}

function AllowedUsersField({
  id,
  className,
  provider,
  value,
  onChange,
}: {
  id: string
  className?: string
  provider: ScmProvider
  value: string
  onChange: (value: string) => void
}) {
  return (
    <Field className={className}>
      <FieldLabel htmlFor={id}>Quem mais pode acionar</FieldLabel>
      <Input
        id={id}
        className="font-mono"
        placeholder="ana, bruno"
        autoCapitalize="none"
        spellCheck={false}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <FieldDescription>
        Usuários do {SCM[provider].name}, separados por vírgula. O agente trabalha com a sua conta, mesmo quando outra
        pessoa aciona. Issues, labels e comentários dos demais são ignorados, mesmo em repositório público.
      </FieldDescription>
    </Field>
  )
}

/** Mostra quem aciona o gatilho e deixa o dono mudar sem refazer o webhook. */
function AllowedUsersEditor({ trigger, provider }: { trigger: Trigger; provider: ScmProvider }) {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [text, setText] = useState("")
  const save = useMutation({
    mutationFn: () => api.updateTrigger(trigger.id, { allowedUsers: parseUsernames(text) }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["triggers"] })
      setOpen(false)
    },
    onError: (err) =>
      toast.error("Não foi possível mudar quem aciona", {
        description: err.message,
      }),
  })
  const others = trigger.allowedUsers.length
  const summary = others === 0 ? "Só o dono" : `Dono e mais ${others}`
  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (next) setText(trigger.allowedUsers.join(", "))
        setOpen(next)
      }}
    >
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={`${summary}: mudar quem aciona ${trigger.repoUrl}`}
          >
            {summary}
          </Button>
        }
      />
      <PopoverContent align="start" className="w-80">
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            save.mutate()
          }}
        >
          <AllowedUsersField id={`users-${trigger.id}`} provider={provider} value={text} onChange={setText} />
          <Button type="submit" size="sm" className="self-start pointer-coarse:h-11" disabled={save.isPending}>
            Salvar
          </Button>
        </form>
      </PopoverContent>
    </Popover>
  )
}

function WebhookInstructions({ trigger, onDone }: { trigger: Trigger; onDone: () => void }) {
  return (
    <Alert className="max-w-xl">
      <WebhookIcon />
      <AlertTitle>
        {trigger.provider === "custom"
          ? "Configure o webhook na ferramenta"
          : `Configure o webhook no ${sourceName(trigger.provider)}`}
      </AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col gap-3">
        <WebhookSteps trigger={trigger} />
        <Button size="sm" variant="outline" className="self-start pointer-coarse:h-11" onClick={onDone}>
          Já configurei
        </Button>
      </AlertDescription>
    </Alert>
  )
}

/** Onde colar a URL e o segredo no servidor do repositório. */
function WebhookSteps({ trigger }: { trigger: Trigger }) {
  if (isTool(trigger.provider)) {
    return <ToolSteps tool={trigger.provider} url={trigger.webhookUrl} secret={trigger.secret ?? ""} />
  }
  const github = trigger.provider === "github"
  const secretLabel = github ? "Secret" : "Token secreto"
  return (
    <>
      {github ? (
        <p>
          No repositório, abra Settings → Webhooks → Add webhook, cole a URL e o secret. Em eventos individuais, marque{" "}
          <strong className="font-medium">Issues</strong>, <strong className="font-medium">Issue comments</strong>,{" "}
          <strong className="font-medium">Pull requests</strong> e{" "}
          <strong className="font-medium">Pull request review comments</strong>.
        </p>
      ) : (
        <p>
          No projeto, abra Configurações → Webhooks, cole a URL e o token secreto e marque os eventos{" "}
          <strong className="font-medium">Issues</strong>, <strong className="font-medium">Comentários</strong> e{" "}
          <strong className="font-medium">Merge requests</strong>.
        </p>
      )}
      <CopyRow label="URL" value={trigger.webhookUrl} />
      <CopyRow label={secretLabel} value={trigger.secret ?? ""} />
      <p className="text-muted-foreground">Chamadas sem esse {github ? "secret" : "token"} são recusadas.</p>
    </>
  )
}

/** O mesmo para o Grafana, o Datadog e as demais ferramentas. */
function ToolSteps({ tool, url, secret }: { tool: ToolSource; url: string; secret: string }) {
  return (
    <>
      {tool === "grafana" && (
        <p>
          Em Alerting → Contact points, crie um contato do tipo <strong className="font-medium">Webhook</strong> com a
          URL. Nas opções, deixe o Authorization Header Scheme como <strong className="font-medium">Bearer</strong> e
          cole o token em Credentials. Depois, use o contato numa política de notificação.
        </p>
      )}
      {tool === "datadog" && (
        <p>
          Em Integrations → Webhooks, crie um webhook com a URL, o payload e os custom headers abaixo. Nos monitores que
          devem acionar o agente, mencione <code className="font-mono">@webhook-nome</code> na mensagem.
        </p>
      )}
      {tool === "custom" && (
        <p>
          Envie um POST para a URL com o token no cabeçalho <code className="font-mono">Authorization: Bearer</code>. O
          corpo pode ser qualquer JSON ou texto; os campos <code className="font-mono">title</code>,{" "}
          <code className="font-mono">url</code> e <code className="font-mono">id</code> são aproveitados. Repetir o
          mesmo id em 24 horas não abre outra tarefa.
        </p>
      )}
      <CopyRow label="URL" value={url} />
      {tool === "datadog" ? (
        <>
          <CopyRow label="Payload" value={DATADOG_PAYLOAD} />
          <CopyRow label="Custom headers" value={authHeader(secret)} />
        </>
      ) : (
        <CopyRow label="Token" value={secret} />
      )}
      {tool === "custom" && <CopyRow label="Teste (curl)" value={curlExample(url, secret)} />}
      <p className="text-muted-foreground">
        Chamadas sem esse token são recusadas. O administrador limita quantas tarefas cada gatilho abre por hora.
      </p>
    </>
  )
}

/** Como o gatilho aparece na lista. */
function triggerTitle(trigger: Trigger): string {
  return trigger.name || trigger.repoUrl.replace(/^https:\/\//, "")
}

/** Mostra de novo a URL e o segredo; o segredo só sai do servidor ao abrir. */
function WebhookPopover({ trigger }: { trigger: Trigger }) {
  const [open, setOpen] = useState(false)
  const webhook = useQuery({
    queryKey: ["trigger-webhook", trigger.id],
    queryFn: () => api.getTriggerWebhook(trigger.id),
    enabled: open,
    gcTime: 0,
    retry: false,
  })
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={`Configurar o webhook de ${triggerTitle(trigger)}`}
          >
            <WebhookIcon data-icon="inline-start" />
            URL e {trigger.provider === "github" ? "secret" : "token"}
          </Button>
        }
      />
      <PopoverContent align="end" className="flex w-[28rem] max-w-[calc(100vw-1rem)] flex-col gap-3">
        {webhook.isPending && <Skeleton className="h-32 w-full" />}
        {webhook.isError && <LoadError what="o webhook" error={webhook.error} onRetry={() => void webhook.refetch()} />}
        {webhook.data && <WebhookSteps trigger={webhook.data} />}
      </PopoverContent>
    </Popover>
  )
}

function TriggerList({ showEmpty }: { showEmpty: boolean }) {
  const queryClient = useQueryClient()
  const list = useQuery({
    queryKey: ["triggers"],
    queryFn: () => api.listTriggers(),
    refetchInterval: 5000,
  })
  const now = new Date()
  const remove = useMutation({
    mutationFn: (id: string) => api.deleteTrigger(id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["triggers"] }),
    onError: (err) =>
      toast.error("Não foi possível remover o gatilho", {
        description: err.message,
      }),
  })
  if (list.isError) {
    return <LoadError what="os gatilhos" error={list.error} onRetry={() => void list.refetch()} />
  }
  if (list.isPending) {
    return <Skeleton className="h-8 w-full" />
  }
  if (list.data.length === 0) {
    return showEmpty ? (
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Nenhum gatilho. Crie um para cada repositório em que o agente deve atuar.
      </p>
    ) : null
  }
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Origem</TableHead>
          <TableHead className="hidden sm:table-cell">Label</TableHead>
          <TableHead className="hidden lg:table-cell">Permissões</TableHead>
          <TableHead className="hidden sm:table-cell">Quem aciona</TableHead>
          <TableHead>Webhook</TableHead>
          <TableHead className="w-10">
            <span className="sr-only">Ações</span>
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {list.data.map((t) => (
          <TableRow key={t.id}>
            <TableCell className="w-full max-w-0">
              {isTool(t.provider) ? (
                <p className="truncate text-sm" title={t.repoUrl || undefined}>
                  {t.name} <span className="text-muted-foreground">· {sourceName(t.provider)}</span>
                </p>
              ) : (
                <p className="truncate font-mono text-xs" title={t.repoUrl}>
                  {triggerTitle(t)}
                </p>
              )}
              <InstructionsEditor trigger={t} />
              {!isTool(t.provider) && <ListenEditor trigger={t} title={triggerTitle(t)} />}
              {!isTool(t.provider) && (
                <div className="-ml-2 sm:hidden">
                  <AllowedUsersEditor trigger={t} provider={t.provider} />
                </div>
              )}
              <p className="text-xs whitespace-normal text-muted-foreground">
                {t.lastEventAt
                  ? `Último evento ${formatRelative(new Date(t.lastEventAt), now)}: ${t.lastEvent}`
                  : "Nenhum evento recebido ainda"}
              </p>
            </TableCell>
            <TableCell className="hidden sm:table-cell">
              {t.label && <Badge variant="outline">{t.label}</Badge>}
            </TableCell>
            <TableCell className="hidden text-xs lg:table-cell">
              {PERMISSION_MODES.find((m) => m.value === t.permissionMode)?.short ?? t.permissionMode}
            </TableCell>
            <TableCell className="hidden sm:table-cell">
              {isTool(t.provider) ? (
                <span className="px-2.5 text-xs text-muted-foreground">Quem tem o token</span>
              ) : (
                <AllowedUsersEditor trigger={t} provider={t.provider} />
              )}
            </TableCell>
            <TableCell>
              <WebhookPopover trigger={t} />
            </TableCell>
            <TableCell>
              <ConfirmDeleteButton
                label={`Remover gatilho de ${triggerTitle(t)}`}
                title="Remover este gatilho?"
                description="Novos eventos desta origem deixam de acionar o agente. Recriar o gatilho gera outra URL e outro token."
                confirmLabel="Remover"
                disabled={remove.isPending}
                onConfirm={() => remove.mutate(t.id)}
              />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  )
}

/** Título da tarefa, com o link do evento quando ele tem um. */
function TaskTitle({ task }: { task: Task }) {
  const text = (
    <>
      <span className="shrink-0 font-mono text-xs text-muted-foreground">
        {task.issueIid ? `${task.project}#${task.issueIid}` : task.project}
      </span>
      <span className="truncate">{task.title}</span>
    </>
  )
  if (!task.issueUrl) {
    return <span className="flex items-center gap-1">{text}</span>
  }
  return (
    <a
      href={task.issueUrl}
      target="_blank"
      rel="noreferrer"
      className="flex items-center gap-1 truncate hover:underline"
    >
      {text}
      <ExternalLinkIcon aria-hidden className="size-3 shrink-0 text-muted-foreground" />
    </a>
  )
}

function TaskList({ onOpenSession }: { onOpenSession: (sandboxId: string, session: string) => void }) {
  const list = usePages(["tasks"], (cursor) => api.listTasks(cursor), 5000)
  const now = new Date()
  return (
    <SettingsGroupBlock title="Tarefas">
      {list.isPending && <Skeleton className="h-8 w-full max-w-xl" />}
      {list.isError && !list.items && (
        <LoadError what="as tarefas" error={list.error} onRetry={() => void list.refetch()} />
      )}
      {list.items?.length === 0 && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Nenhuma tarefa ainda. Elas aparecem aqui quando um evento aciona um gatilho ou uma tarefa agendada é
          executada.
        </p>
      )}
      {!!list.items?.length && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Evento</TableHead>
              <TableHead className="hidden sm:table-cell">Estado</TableHead>
              <TableHead className="hidden xl:table-cell">Branch</TableHead>
              <TableHead className="hidden sm:table-cell">Atualizada</TableHead>
              <TableHead className="sm:w-32">
                <span className="sr-only">Ações</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {list.items.map((t) => (
              <TableRow key={t.id}>
                <TableCell className="w-full max-w-0">
                  <TaskTitle task={t} />
                  <p className="flex items-center gap-2 pt-1 text-xs text-muted-foreground sm:hidden">
                    <Badge variant={TASK_STATE[t.state].variant}>{TASK_STATE[t.state].label}</Badge>
                    {formatRelative(new Date(t.updatedAt), now)}
                  </p>
                  {t.state === "failed" && t.detail && <p className="truncate text-xs text-destructive">{t.detail}</p>}
                </TableCell>
                <TableCell className="hidden sm:table-cell">
                  <Badge variant={TASK_STATE[t.state].variant}>{TASK_STATE[t.state].label}</Badge>
                </TableCell>
                <TableCell className="hidden font-mono text-xs xl:table-cell">{t.branch}</TableCell>
                <TableCell className="hidden text-xs text-muted-foreground sm:table-cell">
                  {formatRelative(new Date(t.updatedAt), now)}
                </TableCell>
                <TableCell>
                  {t.session && t.state === "running" && (
                    <Button
                      variant="outline"
                      size="sm"
                      className="pointer-coarse:h-11"
                      onClick={() => onOpenSession(t.sandboxId, t.session)}
                    >
                      Acompanhar
                    </Button>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      <LoadMore list={list} label="Ver tarefas mais antigas" />
    </SettingsGroupBlock>
  )
}
