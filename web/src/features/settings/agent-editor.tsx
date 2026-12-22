import { useState, type ReactNode } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { ArrowLeftIcon, CircleAlertIcon, CircleCheckIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { api, type Agent, type AgentInput, type AgentPrompt } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { DuplicateForm } from "./duplicate/duplicate-form"
import { agentSlug, draftOf, inputOf, loginError, splitArgs, type Draft } from "./agent-form"

const BASES = [
  { value: "none", label: "Nenhum" },
  { value: "claude", label: "Claude Code" },
  { value: "opencode", label: "OpenCode" },
]
const PROMPTS = [
  { value: "argument", label: "Como argumento" },
  { value: "option", label: "Por uma opção" },
  { value: "none", label: "Não envia" },
]

interface AgentEditorProps {
  agent?: Agent
  /** O rascunho da cópia de um agente e o nome dele. */
  copy?: { from: string; draft: Draft }
  onClose: () => void
}

/** Cadastra um agente (sem `agent`), do zero ou de uma cópia, ou altera um cadastrado. */
export function AgentEditor(props: AgentEditorProps) {
  if (!props.copy) return <Editor {...props} />
  return (
    <DuplicateForm from={props.copy.from} focus="agent-name" onCancel={props.onClose}>
      <Editor {...props} />
    </DuplicateForm>
  )
}

function Editor({ agent, copy, onClose }: AgentEditorProps) {
  const queryClient = useQueryClient()
  const [draft, setDraft] = useState(() => copy?.draft ?? draftOf(agent))
  const [idTouched, setIdTouched] = useState(!!agent)
  const set = (change: Partial<Draft>) => setDraft((d) => ({ ...d, ...change }))
  const args = splitArgs(draft.command)
  const commandError = args === null ? "Feche as aspas." : null
  const save = useMutation({
    mutationFn: (input: AgentInput) => (agent ? api.updateAgent(agent.id, input) : api.createAgent(input)),
    onSuccess: async (saved) => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.agents }),
        queryClient.invalidateQueries({ queryKey: queryKeys.networkHosts }),
      ])
      toast.success(agent ? "Agente salvo" : "Agente cadastrado", { description: savedHint(saved, !agent) })
      onClose()
    },
    onError: toastError("Não foi possível salvar o agente"),
  })
  const login = splitArgs(draft.login)
  const loginProblem = loginError(args, login)
  const ready = draft.name.trim() !== "" && draft.id !== "" && !!args?.length && !loginProblem

  return (
    <section className="flex max-w-4xl flex-col gap-6 px-6 py-5 lg:px-8">
      <div className="flex flex-col gap-3">
        <Button variant="ghost" size="sm" className="-ml-2 self-start pointer-coarse:h-11" onClick={onClose}>
          <ArrowLeftIcon data-icon="inline-start" />
          Agentes homologados
        </Button>
        <div className="flex max-w-[65ch] flex-col gap-1">
          <h2 className="text-base font-semibold break-words">
            {agent ? agent.name : copy ? `Duplicar ${copy.from}` : "Novo agente"}
          </h2>
          <p className="text-sm text-muted-foreground">
            {copy
              ? "Mude o que for diferente, como a instalação ou os destinos. Com instalação própria, a cópia roda a dela, mesmo que o comando seja igual ao do original. A cópia nasce desligada: ligue-a na lista quando estiver pronta."
              : "Um client de agente que a sua empresa usa, como um launcher que abre outros clients. Depois de salvo, ligue-o na lista para ele aparecer na Nova sessão."}
          </p>
        </div>
      </div>
      <form
        className="flex max-w-xl flex-col gap-8"
        onSubmit={(e) => {
          e.preventDefault()
          if (ready && args) save.mutate(inputOf(draft, args, login ?? []))
        }}
      >
        <FieldGroup>
          <TextField
            id="agent-name"
            label="Nome"
            value={draft.name}
            placeholder="ex.: Acme Launcher"
            onChange={(name) => set({ name, ...(idTouched ? {} : { id: agentSlug(name) }) })}
          />
          {!agent && (
            <TextField
              id="agent-id"
              label="Identificador"
              mono
              value={draft.id}
              placeholder="acme-launcher"
              onChange={(id) => {
                setIdTouched(true)
                set({ id: id.toLowerCase() })
              }}
            >
              Aparece na API e na auditoria; não muda depois.
            </TextField>
          )}
          <Field data-invalid={commandError ? true : undefined}>
            <FieldLabel htmlFor="agent-command">Comando</FieldLabel>
            <Input
              id="agent-command"
              className="font-mono"
              placeholder="acme launch claude"
              value={draft.command}
              aria-invalid={commandError ? true : undefined}
              onChange={(e) => set({ command: e.target.value })}
            />
            {commandError ? (
              <FieldError>{commandError}</FieldError>
            ) : (
              <FieldDescription>
                O executável, só pelo nome, e as opções fixas. Cada parte vai entre aspas na sessão: nada aqui vira
                outro comando.
              </FieldDescription>
            )}
          </Field>
          <ChoiceField
            id="agent-base"
            label="Baseado em"
            items={BASES}
            value={draft.base}
            onChange={(base) => set({ base })}
          >
            Para um launcher: a plataforma entrega a ele as ferramentas do agente que ele abre. Baseado no Claude Code,
            o launcher precisa repassar a opção --mcp-config.
          </ChoiceField>
          <ChoiceField
            id="agent-prompt"
            label="Primeira mensagem"
            items={PROMPTS}
            value={draft.prompt}
            onChange={(prompt) => set({ prompt: prompt as AgentPrompt })}
          >
            Como as tarefas e as automações entregam a instrução ao abrir a sessão.
          </ChoiceField>
          {draft.prompt === "option" && (
            <TextField
              id="agent-flag"
              label="Opção da mensagem"
              mono
              value={draft.promptFlag}
              onChange={(promptFlag) => set({ promptFlag })}
            />
          )}
        </FieldGroup>
        <FieldGroup>
          <AreaField
            id="agent-hosts"
            label="Destinos da internet"
            mono
            rows={3}
            value={draft.hosts}
            placeholder={"llm.acme.com.br\n*.acme.com.br"}
            onChange={(hosts) => set({ hosts })}
          >
            Um por linha. São liberados na rede enquanto o agente estiver homologado.
          </AreaField>
          <TextField
            id="agent-env"
            label="Variáveis de que ele precisa"
            mono
            value={draft.env}
            placeholder="ACME_TOKEN"
            onChange={(env) => set({ env })}
          >
            Cada pessoa salva o valor em Variáveis de ambiente.
          </TextField>
          <AreaField
            id="agent-install"
            label="Instalação"
            mono
            rows={4}
            value={draft.install}
            placeholder="RUN npm install -g @acme/cli@1.2.0"
            onChange={(install) => set({ install })}
          >
            Passos do Dockerfile (RUN, ENV) sobre a imagem base da plataforma. O que ficar em $AGENT_HOME/bin entra no
            PATH, e o npm install -g já instala lá. Vira uma imagem do agente, montada nas sandboxes criadas depois.
            Vazio, o executável precisa estar na imagem do blueprint.
          </AreaField>
          <AreaField
            id="agent-install-hosts"
            label="Destinos só da instalação"
            mono
            rows={2}
            value={draft.installHosts}
            placeholder="downloads.acme.com.br"
            onChange={(installHosts) => set({ installHosts })}
          >
            Um por linha: de onde a instalação baixa o executável. São liberados na rede só enquanto ela roda, e as
            sandboxes não os alcançam depois.
          </AreaField>
          {agent?.build && <InstallStatus agent={agent} />}
        </FieldGroup>
        <FieldGroup>
          <Field data-invalid={loginProblem ? true : undefined}>
            <FieldLabel htmlFor="agent-login">Comando de login</FieldLabel>
            <Input
              id="agent-login"
              className="font-mono"
              placeholder="acme login --remote"
              value={draft.login}
              aria-invalid={loginProblem ? true : undefined}
              onChange={(e) => set({ login: e.target.value })}
            />
            {loginProblem ? (
              <FieldError>{loginProblem}</FieldError>
            ) : (
              <FieldDescription>
                Para um client com login próprio. Aparece na Nova sessão como "{draft.name.trim() || "Agente"}: entrar",
                homologado junto com o agente: a pessoa abre essa sessão uma vez e depois usa o agente. Vazio, não há
                login.
              </FieldDescription>
            )}
          </Field>
          <TextField
            id="agent-state-env"
            label="Variável da pasta de estado"
            mono
            value={draft.stateEnv}
            placeholder="ACME_HOME"
            onChange={(stateEnv) => set({ stateEnv: stateEnv.toUpperCase() })}
          >
            A variável em que o client lê onde guardar o login e a configuração. A plataforma a aponta para uma pasta da
            pessoa que vale em todas as sandboxes dela; sem isso, o login se perde a cada sandbox.
          </TextField>
        </FieldGroup>
        <Button
          type="submit"
          className="self-start pointer-coarse:h-11"
          disabled={!ready || save.isPending || agent?.build === "building"}
        >
          {save.isPending && <Spinner data-icon="inline-start" />}
          {agent ? "Salvar" : "Cadastrar agente"}
        </Button>
      </form>
    </section>
  )
}

/** O que a pessoa precisa saber depois de salvar. */
function savedHint(saved: Agent, created: boolean): string | undefined {
  if (saved.build === "building") return "A instalação começou; a lista mostra quando terminar."
  return created ? "Ligue-o na lista para as pessoas poderem escolher." : undefined
}

/** Como está a última instalação; se falhou, o fim da saída dela. */
function InstallStatus({ agent }: { agent: Agent }) {
  const text = {
    building: "Instalando. Dá para salvar de novo quando terminar.",
    ready: "Instalado. As sandboxes criadas depois da instalação recebem o agente.",
    failed: "A última instalação falhou. Corrija os passos e salve para tentar de novo.",
  }[agent.build ?? "ready"]
  return (
    <div className="flex flex-col gap-2" role="status">
      <p className="flex items-start gap-2 text-sm">
        {agent.build === "building" && <Spinner className="mt-0.5 shrink-0" />}
        {agent.build === "ready" && <CircleCheckIcon className="mt-0.5 size-4 shrink-0 text-primary" aria-hidden />}
        {agent.build === "failed" && (
          <CircleAlertIcon className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden />
        )}
        {text}
      </p>
      {agent.build === "failed" && agent.buildLog && (
        <pre className="max-h-64 overflow-auto rounded-md border border-border bg-muted/50 p-3 font-mono text-xs break-words whitespace-pre-wrap">
          {agent.buildLog}
        </pre>
      )}
    </div>
  )
}

interface FieldProps {
  id: string
  label: string
  value: string
  placeholder?: string
  mono?: boolean
  onChange: (value: string) => void
  children?: ReactNode
}

function TextField({ id, label, value, placeholder, mono, onChange, children }: FieldProps) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        className={mono ? "font-mono" : undefined}
        placeholder={placeholder}
        value={value}
        autoComplete="off"
        onChange={(e) => onChange(e.target.value)}
      />
      {children && <FieldDescription>{children}</FieldDescription>}
    </Field>
  )
}

function AreaField({ id, label, value, placeholder, mono, rows, onChange, children }: FieldProps & { rows: number }) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Textarea
        id={id}
        rows={rows}
        className={mono ? "font-mono" : undefined}
        placeholder={placeholder}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      {children && <FieldDescription>{children}</FieldDescription>}
    </Field>
  )
}

function ChoiceField({
  id,
  label,
  items,
  value,
  onChange,
  children,
}: Omit<FieldProps, "placeholder" | "mono"> & {
  items: { value: string; label: string }[]
}) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Select items={items} value={value} onValueChange={(v) => v && onChange(v)}>
        <SelectTrigger id={id} className="w-full max-w-56 pointer-coarse:h-11">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {items.map((i) => (
              <SelectItem key={i.value} value={i.value}>
                {i.label}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
      <FieldDescription>{children}</FieldDescription>
    </Field>
  )
}
