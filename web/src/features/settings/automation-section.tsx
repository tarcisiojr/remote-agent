import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { BotIcon, CopyIcon, ExternalLinkIcon, Trash2Icon, WebhookIcon } from "lucide-react"
import { toast } from "sonner"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table"
import { api, type Task, type Trigger } from "@/lib/api"
import { formatRelative } from "@/lib/session-status"
import { validateRepoUrl } from "../sandboxes/new-sandbox-popover"
import { SettingsSection } from "./settings-section"

export const PERMISSION_MODES = [
  { value: "bypassPermissions", label: "Autônomo (sem pedir aprovação)" },
  { value: "acceptEdits", label: "Aceita edições, pede para comandos" },
  { value: "auto", label: "Automático (classificador decide)" },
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
    toast.error("Não foi possível copiar", { description: "Selecione o texto e copie manualmente." })
  }
}

/**
 * Agentes autônomos: uma issue com a label do gatilho abre uma sandbox e o
 * agente trabalha até abrir o MR; comentários "/agent …" no MR continuam o trabalho.
 */
export function AutomationSection({ onOpenSession }: { onOpenSession: (sandboxId: string, session: string) => void }) {
  return (
    <SettingsSection
      title="Automação"
      description='Agentes que trabalham sozinhos a partir de eventos do GitLab. Uma issue com a label do gatilho abre uma sandbox sua com o repositório; o agente cria o branch, implementa e abre um MR draft. Comente "/agent <instrução>" no MR para ele continuar.'
    >
      <NewTriggerForm />
      <TriggerList />
      <TaskList onOpenSession={onOpenSession} />
    </SettingsSection>
  )
}

function NewTriggerForm() {
  const queryClient = useQueryClient()
  const blueprints = useQuery({ queryKey: ["blueprints"], queryFn: () => api.listBlueprints() })
  const [repoUrl, setRepoUrl] = useState("")
  const [label, setLabel] = useState("agent")
  const [mode, setMode] = useState<string | null>("bypassPermissions")
  const [blueprint, setBlueprint] = useState<string | null>(null)
  const [created, setCreated] = useState<Trigger | null>(null)
  const repoError = validateRepoUrl(repoUrl.trim())
  const chosen = blueprint ?? blueprints.data?.[0]?.id ?? null

  const create = useMutation({
    mutationFn: () =>
      api.createTrigger({ repoUrl: repoUrl.trim(), label: label.trim(), blueprint: chosen ?? "", permissionMode: mode ?? undefined }),
    onSuccess: async (t) => {
      setCreated(t)
      setRepoUrl("")
      await queryClient.invalidateQueries({ queryKey: ["triggers"] })
    },
    onError: (err) => toast.error("Não foi possível criar o gatilho", { description: err.message }),
  })

  const bpItems = (blueprints.data ?? []).map((b) => ({ value: b.id, label: b.name }))
  return (
    <div className="flex flex-col gap-4">
      <form
        className="max-w-xl"
        onSubmit={(e) => {
          e.preventDefault()
          if (repoUrl && !repoError && chosen) create.mutate()
        }}
      >
        <FieldGroup>
          <Field data-invalid={repoError ? true : undefined}>
            <FieldLabel htmlFor="trigger-repo">Repositório</FieldLabel>
            <Input
              id="trigger-repo"
              className="font-mono"
              placeholder="https://gitlab.com/grupo/projeto.git"
              value={repoUrl}
              onChange={(e) => setRepoUrl(e.target.value)}
              aria-invalid={repoError ? true : undefined}
            />
            {repoError && <FieldError>{repoError}</FieldError>}
          </Field>
          <div className="grid gap-4 sm:grid-cols-3">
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
            <Field>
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
          </div>
          <FieldDescription>
            A sandbox é isolada e só acessa os domínios liberados; o agente nunca faz merge: o MR sempre espera revisão.
          </FieldDescription>
          <Button type="submit" size="sm" className="self-start" disabled={!repoUrl || !!repoError || !chosen || create.isPending}>
            <WebhookIcon data-icon="inline-start" />
            Criar gatilho
          </Button>
        </FieldGroup>
      </form>
      {created && <WebhookInstructions trigger={created} onDone={() => setCreated(null)} />}
    </div>
  )
}

function WebhookInstructions({ trigger, onDone }: { trigger: Trigger; onDone: () => void }) {
  return (
    <Alert className="max-w-xl">
      <WebhookIcon />
      <AlertTitle>Configure o webhook no GitLab</AlertTitle>
      <AlertDescription className="flex flex-col gap-3">
        <p>
          No projeto, abra Configurações → Webhooks, cole a URL e o token secreto e marque os eventos{" "}
          <strong className="font-medium">Issues</strong> e <strong className="font-medium">Comentários</strong>. O
          token aparece só agora.
        </p>
        <CopyRow label="URL" value={trigger.webhookUrl} />
        <CopyRow label="Token secreto" value={trigger.secret ?? ""} />
        <Button size="sm" variant="outline" className="self-start" onClick={onDone}>
          Já configurei
        </Button>
      </AlertDescription>
    </Alert>
  )
}

function CopyRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex min-w-0 items-center gap-2">
      <span className="w-28 shrink-0 text-xs text-muted-foreground">{label}</span>
      <code className="min-w-0 flex-1 truncate rounded-md bg-muted px-2 py-1 font-mono text-xs">{value}</code>
      <Button variant="ghost" size="icon-sm" aria-label={`Copiar ${label}`} onClick={() => void copy(value, label)}>
        <CopyIcon />
      </Button>
    </div>
  )
}

function TriggerList() {
  const queryClient = useQueryClient()
  const list = useQuery({ queryKey: ["triggers"], queryFn: () => api.listTriggers() })
  const remove = useMutation({
    mutationFn: (id: string) => api.deleteTrigger(id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["triggers"] }),
  })
  if (!list.data?.length) {
    return null
  }
  return (
    <div className="flex flex-col gap-2">
      <h3 className="text-xs font-medium text-muted-foreground">Gatilhos</h3>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>Repositório</TableHead>
            <TableHead>Label</TableHead>
            <TableHead>Permissões</TableHead>
            <TableHead>Webhook</TableHead>
            <TableHead className="w-10">
              <span className="sr-only">Ações</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {list.data.map((t) => (
            <TableRow key={t.id}>
              <TableCell className="font-mono text-xs">{t.repoUrl.replace(/^https:\/\//, "")}</TableCell>
              <TableCell>
                <Badge variant="outline">{t.label}</Badge>
              </TableCell>
              <TableCell className="text-xs">{PERMISSION_MODES.find((m) => m.value === t.permissionMode)?.label ?? t.permissionMode}</TableCell>
              <TableCell>
                <Button variant="ghost" size="sm" onClick={() => void copy(t.webhookUrl, "URL do webhook")}>
                  <CopyIcon data-icon="inline-start" />
                  Copiar URL
                </Button>
              </TableCell>
              <TableCell>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  aria-label={`Remover gatilho de ${t.repoUrl}`}
                  onClick={() => remove.mutate(t.id)}
                >
                  <Trash2Icon />
                </Button>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}

function TaskList({ onOpenSession }: { onOpenSession: (sandboxId: string, session: string) => void }) {
  const list = useQuery({ queryKey: ["tasks"], queryFn: () => api.listTasks(), refetchInterval: 5000 })
  const now = new Date()
  return (
    <div className="flex flex-col gap-2">
      <h3 className="text-xs font-medium text-muted-foreground">Tarefas autônomas</h3>
      {list.data?.length === 0 && (
        <Empty className="items-start border-0 p-0">
          <EmptyHeader className="items-start text-left">
            <EmptyMedia variant="icon">
              <BotIcon />
            </EmptyMedia>
            <EmptyTitle>Nenhuma tarefa ainda</EmptyTitle>
            <EmptyDescription>Coloque a label do gatilho numa issue para o agente começar.</EmptyDescription>
          </EmptyHeader>
        </Empty>
      )}
      {!!list.data?.length && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Issue</TableHead>
              <TableHead>Estado</TableHead>
              <TableHead>Branch</TableHead>
              <TableHead>Atualizada</TableHead>
              <TableHead className="w-32">
                <span className="sr-only">Ações</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {list.data.map((t) => (
              <TableRow key={t.id}>
                <TableCell className="max-w-72">
                  <a href={t.issueUrl} target="_blank" rel="noreferrer" className="flex items-center gap-1 truncate hover:underline">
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
                <TableCell className="font-mono text-xs">{t.branch}</TableCell>
                <TableCell className="text-xs text-muted-foreground">{formatRelative(new Date(t.updatedAt), now)}</TableCell>
                <TableCell>
                  {t.session && t.state === "running" && (
                    <Button variant="outline" size="sm" onClick={() => onOpenSession(t.sandboxId, t.session)}>
                      Acompanhar
                    </Button>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </div>
  )
}
