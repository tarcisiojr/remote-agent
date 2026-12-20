import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CopyIcon, ExternalLinkIcon, PencilIcon, PlusIcon, UnplugIcon, WebhookIcon } from "lucide-react"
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
import { api, type Task, type Trigger } from "@/lib/api"
import { parseUsernames, repoProvider, SCM, type ScmProvider } from "@/lib/scm"
import { formatRelative } from "@/lib/session-status"
import { validateRepoUrl } from "../sandboxes/new-sandbox-popover"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { LoadError } from "./load-error"
import { SettingsGroupBlock, SettingsSection } from "./settings-section"

export const PERMISSION_MODES = [
  {
    value: "bypassPermissions",
    label: "Autônomo (sem pedir aprovação)",
    short: "Autônomo",
  },
  {
    value: "acceptEdits",
    label: "Aceita edições, pede para comandos",
    short: "Aceita edições",
  },
  {
    value: "auto",
    label: "Automático (classificador decide)",
    short: "Automático",
  },
] as const

const TASK_STATE: Record<Task["state"], { label: string; variant: "default" | "secondary" | "destructive" }> = {
  starting: { label: "preparando", variant: "secondary" },
  running: { label: "trabalhando", variant: "default" },
  failed: { label: "falhou", variant: "destructive" },
}

async function copy(text: string, what: string) {
  try {
    await navigator.clipboard.writeText(text)
    toast.success(`${what} copiado`)
  } catch {
    toast.error("Não foi possível copiar", {
      description: "Selecione o texto e copie manualmente.",
    })
  }
}

/**
 * Agentes autônomos: uma issue com a label do gatilho abre uma sandbox e o
 * agente trabalha até abrir o MR; comentários "/agent …" no MR continuam o trabalho.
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
    <SettingsSection id="automation"
      title="Automação"
      description={
        <>
          Uma issue com a label do gatilho abre uma sandbox, e o agente trabalha até abrir um MR ou PR em rascunho.
          Comente <code className="font-mono">/agent</code> e a instrução nele para o trabalho continuar. Só você e quem
          você liberar acionam os seus gatilhos.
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
      <TaskList onOpenSession={onOpenSession} />
    </SettingsSection>
  )
}

/** Contas conectadas; undefined enquanto não se sabe. */
function useScmAccounts(): Record<ScmProvider, boolean | undefined> & { githubURL?: string } {
  const gitlab = useQuery({ queryKey: ["gitlab"], queryFn: () => api.getGitLab() })
  const github = useQuery({ queryKey: ["github"], queryFn: () => api.getGitHub() })
  return { gitlab: gitlab.data?.configured, github: github.data?.configured, githubURL: github.data?.baseUrl }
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
  const [repoUrl, setRepoUrl] = useState("")
  const [repoTouched, setRepoTouched] = useState(false)
  const [label, setLabel] = useState("agent")
  const [mode, setMode] = useState<string | null>("bypassPermissions")
  const [blueprint, setBlueprint] = useState<string | null>(null)
  const [users, setUsers] = useState("")
  const [instructions, setInstructions] = useState("")
  const accounts = useScmAccounts()
  const provider = repoProvider(repoUrl.trim(), accounts.githubURL)
  const repoError = validateRepoUrl(repoUrl.trim())
  const shownRepoError = repoTouched ? repoError : null
  const chosen = blueprint ?? blueprints.data?.[0]?.id ?? null

  const create = useMutation({
    mutationFn: () =>
      api.createTrigger({
        repoUrl: repoUrl.trim(),
        label: label.trim(),
        blueprint: chosen ?? "",
        permissionMode: mode ?? undefined,
        allowedUsers: parseUsernames(users),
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

  const bpItems = (blueprints.data ?? []).map((b) => ({
    value: b.id,
    label: b.name,
  }))
  return (
    <form
      className="max-w-xl"
      aria-label="Novo gatilho"
      onSubmit={(e) => {
        e.preventDefault()
        if (repoUrl && !repoError && chosen) create.mutate()
      }}
    >
      <FieldGroup>
        <Field data-invalid={shownRepoError ? true : undefined}>
          <FieldLabel htmlFor="trigger-repo">Repositório</FieldLabel>
          <Input
            id="trigger-repo"
            autoFocus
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
              Sua conta do {SCM[provider].name} ainda não está conectada. O gatilho só funciona depois disso.
            </FieldDescription>
          )}
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field>
            <FieldLabel htmlFor="trigger-label">Label da issue</FieldLabel>
            <Input id="trigger-label" value={label} onChange={(e) => setLabel(e.target.value)} />
          </Field>
          <Field>
            <FieldLabel htmlFor="trigger-blueprint">Blueprint</FieldLabel>
            <Select items={bpItems} value={chosen} onValueChange={(v) => setBlueprint(v as string | null)}>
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
          </Field>
          <Field className="sm:col-span-2">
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
          <InstructionsField
            id="trigger-instructions"
            className="sm:col-span-2"
            value={instructions}
            onChange={setInstructions}
          />
          <AllowedUsersField
            id="trigger-users"
            className="sm:col-span-2"
            provider={provider}
            value={users}
            onChange={setUsers}
          />
        </div>
        <FieldDescription>
          A sandbox é isolada e só acessa os domínios liberados; o MR ou PR nasce como rascunho e espera revisão.
          Ao criar, você recebe a URL e o {provider === "github" ? "secret" : "token"} para colar no webhook do{" "}
          {SCM[provider].name}.
        </FieldDescription>
        <div className="flex gap-2">
          <Button
            type="submit"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={!repoUrl || !!repoError || !chosen || create.isPending}
          >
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
  value,
  onChange,
}: {
  id: string
  className?: string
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
        placeholder="Ex.: analise a causa e responda na descrição do PR. Não mexa em migrações."
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      <FieldDescription>
        O que fazer ao receber uma issue. Valem mais que o texto dela e que os passos padrão: criar o branch,
        implementar, testar e abrir o MR ou PR.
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
    mutationFn: () => api.setTriggerInstructions(trigger.id, text),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["triggers"] })
      setOpen(false)
    },
    onError: (err) => toast.error("Não foi possível salvar as instruções", { description: err.message }),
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
            aria-label={`Instruções do gatilho de ${trigger.repoUrl}`}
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
          <InstructionsField id={`instructions-${trigger.id}`} value={text} onChange={setText} />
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
        pessoa aciona.
      </FieldDescription>
    </Field>
  )
}

/** Mostra quem aciona o gatilho e deixa o dono mudar sem refazer o webhook. */
function AllowedUsersEditor({ trigger }: { trigger: Trigger }) {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [text, setText] = useState("")
  const save = useMutation({
    mutationFn: () => api.setTriggerUsers(trigger.id, parseUsernames(text)),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["triggers"] })
      setOpen(false)
    },
    onError: (err) => toast.error("Não foi possível mudar quem aciona", { description: err.message }),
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
          <AllowedUsersField id={`users-${trigger.id}`} provider={trigger.provider} value={text} onChange={setText} />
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
      <AlertTitle>Configure o webhook no {SCM[trigger.provider].name}</AlertTitle>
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
  const github = trigger.provider === "github"
  const secretLabel = github ? "Secret" : "Token secreto"
  return (
    <>
      {github ? (
        <p>
          No repositório, abra Settings → Webhooks → Add webhook, cole a URL e o secret e escolha o content type{" "}
          <strong className="font-medium">application/json</strong>. Em eventos individuais, marque{" "}
          <strong className="font-medium">Issues</strong>, <strong className="font-medium">Issue comments</strong> e{" "}
          <strong className="font-medium">Pull request review comments</strong>.
        </p>
      ) : (
        <p>
          No projeto, abra Configurações → Webhooks, cole a URL e o token secreto e marque os eventos{" "}
          <strong className="font-medium">Issues</strong> e <strong className="font-medium">Comentários</strong>.
        </p>
      )}
      <CopyRow label="URL" value={trigger.webhookUrl} />
      <CopyRow label={secretLabel} value={trigger.secret ?? ""} />
      <p className="text-muted-foreground">Chamadas sem esse {github ? "secret" : "token"} são recusadas.</p>
    </>
  )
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
            aria-label={`Configurar o webhook de ${trigger.repoUrl}`}
          >
            <WebhookIcon data-icon="inline-start" />
            URL e {trigger.provider === "github" ? "secret" : "token"}
          </Button>
        }
      />
      <PopoverContent align="end" className="flex w-[28rem] max-w-[calc(100vw-1rem)] flex-col gap-3">
        {webhook.isPending && <Skeleton className="h-32 w-full" />}
        {webhook.isError && (
          <LoadError what="o webhook" error={webhook.error} onRetry={() => void webhook.refetch()} />
        )}
        {webhook.data && <WebhookSteps trigger={webhook.data} />}
      </PopoverContent>
    </Popover>
  )
}

function CopyRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex min-w-0 items-center gap-2">
      <span className="w-24 shrink-0 text-xs text-muted-foreground">{label}</span>
      <code className="min-w-0 flex-1 truncate rounded-md bg-muted px-2 py-1 font-mono text-xs">{value}</code>
      <Button
        variant="ghost"
        size="icon-sm"
        className="pointer-coarse:size-11"
        aria-label={`Copiar ${label}`}
        onClick={() => void copy(value, label)}
      >
        <CopyIcon />
      </Button>
    </div>
  )
}

function TriggerList({ showEmpty }: { showEmpty: boolean }) {
  const queryClient = useQueryClient()
  const list = useQuery({
    queryKey: ["triggers"],
    queryFn: () => api.listTriggers(),
  })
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
          <TableHead>Repositório</TableHead>
          <TableHead className="hidden sm:table-cell">Label</TableHead>
          <TableHead className="hidden lg:table-cell">Permissões</TableHead>
          <TableHead>Quem aciona</TableHead>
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
              <p className="truncate font-mono text-xs" title={t.repoUrl}>
                {t.repoUrl.replace(/^https:\/\//, "")}
              </p>
              <InstructionsEditor trigger={t} />
            </TableCell>
            <TableCell className="hidden sm:table-cell">
              <Badge variant="outline">{t.label}</Badge>
            </TableCell>
            <TableCell className="hidden text-xs lg:table-cell">
              {PERMISSION_MODES.find((m) => m.value === t.permissionMode)?.short ?? t.permissionMode}
            </TableCell>
            <TableCell>
              <AllowedUsersEditor trigger={t} />
            </TableCell>
            <TableCell>
              <WebhookPopover trigger={t} />
            </TableCell>
            <TableCell>
              <ConfirmDeleteButton
                label={`Remover gatilho de ${t.repoUrl}`}
                title="Remover este gatilho?"
                description="Novas issues e comentários deste repositório deixam de acionar o agente. Recriar o gatilho gera outra URL e outro token."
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

function TaskList({ onOpenSession }: { onOpenSession: (sandboxId: string, session: string) => void }) {
  const list = useQuery({
    queryKey: ["tasks"],
    queryFn: () => api.listTasks(),
    refetchInterval: 5000,
  })
  const now = new Date()
  return (
    <SettingsGroupBlock title="Tarefas">
      {list.isPending && <Skeleton className="h-8 w-full max-w-xl" />}
      {list.isError && <LoadError what="as tarefas" error={list.error} onRetry={() => void list.refetch()} />}
      {list.data?.length === 0 && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Nenhuma tarefa ainda. Elas aparecem aqui quando uma issue recebe a label do gatilho.
        </p>
      )}
      {!!list.data?.length && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Issue</TableHead>
              <TableHead>Estado</TableHead>
              <TableHead className="hidden xl:table-cell">Branch</TableHead>
              <TableHead>Atualizada</TableHead>
              <TableHead className="w-32">
                <span className="sr-only">Ações</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {list.data.map((t) => (
              <TableRow key={t.id}>
                <TableCell className="w-full max-w-0">
                  <a
                    href={t.issueUrl}
                    target="_blank"
                    rel="noreferrer"
                    className="flex items-center gap-1 truncate hover:underline"
                  >
                    <span className="font-mono text-xs text-muted-foreground">
                      {t.project}#{t.issueIid}
                    </span>
                    <span className="truncate">{t.title}</span>
                    <ExternalLinkIcon aria-hidden className="size-3 shrink-0 text-muted-foreground" />
                  </a>
                  {t.state === "failed" && t.detail && <p className="truncate text-xs text-destructive">{t.detail}</p>}
                </TableCell>
                <TableCell>
                  <Badge variant={TASK_STATE[t.state].variant}>{TASK_STATE[t.state].label}</Badge>
                </TableCell>
                <TableCell className="hidden font-mono text-xs xl:table-cell">{t.branch}</TableCell>
                <TableCell className="text-xs text-muted-foreground">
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
    </SettingsGroupBlock>
  )
}
