import { useEffect, useRef, useState } from "react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { ArrowLeftIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { api, type Playbook, type PlaybookField, type ProfileItem } from "@/lib/api"
import { agentLabel } from "@/lib/agent-label"
import { badKeys, fieldsOf } from "@/lib/playbooks"
import { queryKeys } from "@/lib/query-keys"
import { validateRepoUrl } from "@/lib/repo-url"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { focusField, onEscape } from "../duplicate/use-duplicate"
import { NewerVersion } from "./newer-version"
import { useRefreshProfiles } from "./use-refresh-profiles"

/** O que se abre no editor: um playbook novo, um exemplo, uma cópia ou o que já existe. */
export interface PlaybookDraft {
  playbook: Playbook
  item?: ProfileItem
  example?: boolean
  /** O nome do playbook de que este é a cópia. */
  copyOf?: string
}

const EXAMPLE_TEXT = `Corrija este defeito: {{sintoma}}

1. Reproduza com um teste que falhe.
2. Ache a causa e corrija com a menor mudança.`

/** Edição de um playbook. Nada é gravado antes de salvar, nem o que veio de um exemplo. */
export function PlaybookEditor({
  level,
  draft,
  playbooks,
  onClose,
}: {
  level: string
  draft: PlaybookDraft
  playbooks: ProfileItem[]
  onClose: () => void
}) {
  const refresh = useRefreshProfiles()
  // O botão que abriu o editor saiu da tela: quem usa teclado ou leitor de tela segue daqui.
  const heading = useRef<HTMLHeadingElement>(null)
  const back = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (draft.copyOf) focusField("playbook-name")
    else heading.current?.focus()
  }, [draft])
  const [p, setP] = useState(draft.playbook)
  // Um campo que sai do texto por um instante, enquanto a pessoa escreve, volta como estava.
  const [known, setKnown] = useState(draft.playbook.fields)
  const fields = fieldsOf(p.text, known)
  const set = (to: Partial<Playbook>) => setP({ ...p, ...to })
  const setField = (field: PlaybookField) => setKnown([...known.filter((f) => f.key !== field.key), field])
  const playbook: Playbook = { ...p, fields }
  const bad = badKeys(p.text)
  const repoError = validateRepoUrl(p.repoUrl?.trim() ?? "")
  const { item } = draft
  const newest = playbooks.find((o) => o.id === item?.id)
  const outdated = newest !== undefined && newest.version !== item?.version
  const changed = JSON.stringify(playbook) !== JSON.stringify(draft.playbook)
  const complete =
    !!p.name.trim() && !!p.text.trim() && bad.length === 0 && !repoError && fields.every((f) => !fieldError(f))
  const save = useMutation({
    mutationFn: () => {
      const clean = { ...playbook, repoUrl: p.repoUrl?.trim(), fields: fields.map(cleanField) }
      return item ? api.updatePlaybook(item.id, clean, item.version) : api.createPlaybook(level, clean)
    },
    onSuccess: async (saved) => {
      await refresh()
      toast.success(`Playbook ${saved.name} salvo`, {
        description: item ? "O que roda sozinho com ele segue na versão antiga até o dono aceitar a nova." : undefined,
      })
      onClose()
    },
    onError: () => refresh(),
  })
  const title = item
    ? `Editar ${item.name}`
    : draft.example
      ? "Conferir o exemplo"
      : draft.copyOf
        ? `Duplicar ${draft.copyOf}`
        : "Novo playbook"
  return (
    <section
      className="flex max-w-4xl flex-col gap-5 px-6 py-5 lg:px-8"
      // Pelo botão de voltar, que pergunta antes de descartar o que a pessoa escreveu.
      onKeyDown={(e) => {
        if (draft.copyOf) onEscape(() => back.current?.querySelector("button")?.click())(e)
      }}
    >
      <div ref={back} className="flex flex-col gap-3">
        {changed ? (
          <ConfirmDeleteButton
            label="Voltar para Perfis e skills"
            title="Descartar o que você escreveu?"
            description="O playbook não foi salvo."
            confirmLabel="Descartar"
            icon={<ArrowLeftIcon data-icon="inline-start" />}
            text="Perfis e skills"
            className="-ml-2 self-start"
            onConfirm={onClose}
          />
        ) : (
          <Button variant="ghost" size="sm" className="-ml-2 self-start pointer-coarse:h-11" onClick={onClose}>
            <ArrowLeftIcon data-icon="inline-start" />
            Perfis e skills
          </Button>
        )}
        <div className="flex max-w-[65ch] flex-col gap-1">
          <h2 ref={heading} tabIndex={-1} className="text-base font-semibold break-words outline-none">
            {title}
          </h2>
          <p className="text-sm text-muted-foreground">
            {item
              ? "Salvar cria outra versão. As tarefas em curso e os gatilhos seguem na que já usam."
              : "Nada foi salvo ainda. Escreva o pedido como você o faria ao agente e deixe entre chaves duplas o que muda de uma vez para outra."}
          </p>
        </div>
      </div>
      <form
        aria-label={title}
        className="max-w-2xl"
        onSubmit={(e) => {
          e.preventDefault()
          if (complete && !outdated) save.mutate()
        }}
      >
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="playbook-name">Nome</FieldLabel>
            <Input
              id="playbook-name"
              maxLength={80}
              required
              placeholder="Corrigir um defeito"
              className="pointer-coarse:h-11"
              value={p.name}
              onChange={(e) => set({ name: e.target.value })}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="playbook-description">Descrição (opcional)</FieldLabel>
            <Input
              id="playbook-description"
              maxLength={300}
              className="pointer-coarse:h-11"
              value={p.description}
              onChange={(e) => set({ description: e.target.value })}
            />
            <FieldDescription>Aparece a quem escolhe. O agente não a recebe.</FieldDescription>
          </Field>
          <Field data-invalid={bad.length > 0 ? true : undefined}>
            <FieldLabel htmlFor="playbook-text">Pedido</FieldLabel>
            <Textarea
              id="playbook-text"
              required
              spellCheck={false}
              className="max-h-[60vh] min-h-56 font-mono leading-5"
              placeholder={EXAMPLE_TEXT}
              aria-invalid={bad.length > 0 ? true : undefined}
              value={p.text}
              onChange={(e) => {
                setKnown([...fields, ...known.filter((k) => !fields.some((f) => f.key === k.key))])
                set({ text: e.target.value })
              }}
            />
            {bad.length > 0 ? (
              <FieldError>
                Mude o nome {bad.map((k) => `{{${k}}}`).join(", ")}: use letras minúsculas sem acento, números e _, com
                uma letra no começo.
              </FieldError>
            ) : (
              <FieldDescription>
                Em Markdown. Cada <code className="font-mono">{"{{campo}}"}</code> do texto vira um campo abaixo. Não
                escreva senhas nem tokens: cite o nome da variável de ambiente.
              </FieldDescription>
            )}
          </Field>
          {fields.length > 0 && (
            <div role="group" aria-labelledby="playbook-fields" className="flex flex-col gap-3">
              <h3 id="playbook-fields" className="text-sm font-semibold">
                Campos a preencher
              </h3>
              <ul className="flex flex-col divide-y divide-border border-y border-border">
                {fields.map((f) => (
                  <FieldRow key={f.key} field={f} onChange={setField} />
                ))}
              </ul>
            </div>
          )}
          <Suggestions playbook={p} repoError={repoError} onChange={set} />
          {save.isError && <FieldError>{save.error.message}</FieldError>}
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="submit"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={!complete || save.isPending || outdated || (!!item && !changed)}
            >
              {save.isPending && <Spinner data-icon="inline-start" />}
              Salvar playbook
            </Button>
            {outdated && <NewerVersion onLoad={onClose} />}
          </div>
        </FieldGroup>
      </form>
    </section>
  )
}

const optionsOf = (f: PlaybookField) => (f.options ?? []).map((o) => o.trim()).filter(Boolean)

const cleanField = (f: PlaybookField): PlaybookField => ({
  ...f,
  label: f.label.trim(),
  options: f.type === "choice" ? optionsOf(f) : undefined,
  initial: f.initial || undefined,
})

/** O que falta num campo; vazio, está pronto. */
function fieldError(f: PlaybookField): string {
  if (!f.label.trim()) return "Diga o que a pessoa preenche aqui."
  if (f.type === "choice" && new Set(optionsOf(f)).size < 2) return "Escreva pelo menos duas opções diferentes."
  return ""
}

const TYPES = [
  { value: "text", label: "Texto" },
  { value: "choice", label: "Escolha" },
]
const NO_INITIAL = "none"

function FieldRow({ field, onChange }: { field: PlaybookField; onChange: (field: PlaybookField) => void }) {
  const id = `playbook-field-${field.key}`
  const set = (to: Partial<PlaybookField>) => onChange({ ...field, ...to })
  const options = [...new Set(optionsOf(field))]
  const error = fieldError(field)
  return (
    <li className="flex flex-col gap-3 py-3">
      <p className="font-mono text-sm break-all">{`{{${field.key}}}`}</p>
      <div className="grid gap-3 sm:grid-cols-[2fr_1fr]">
        <Field>
          <FieldLabel htmlFor={`${id}-label`}>Rótulo</FieldLabel>
          <Input
            id={`${id}-label`}
            maxLength={80}
            required
            className="pointer-coarse:h-11"
            value={field.label}
            onChange={(e) => set({ label: e.target.value })}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor={`${id}-type`}>Tipo</FieldLabel>
          <OptionSelect
            id={`${id}-type`}
            options={TYPES}
            value={field.type}
            // O valor de um tipo não serve ao outro.
            onChange={(type) => set({ type: type as PlaybookField["type"], initial: "" })}
          />
        </Field>
      </div>
      {field.type === "choice" && (
        <Field>
          <FieldLabel htmlFor={`${id}-options`}>Opções, uma por linha</FieldLabel>
          <Textarea
            id={`${id}-options`}
            className="max-h-48"
            value={(field.options ?? []).join("\n")}
            onChange={(e) => {
              const next = e.target.value.split("\n")
              set({ options: next, initial: next.includes(field.initial ?? "") ? field.initial : "" })
            }}
          />
        </Field>
      )}
      <Field>
        <FieldLabel htmlFor={`${id}-initial`}>Valor inicial (opcional)</FieldLabel>
        {field.type === "choice" ? (
          <OptionSelect
            id={`${id}-initial`}
            options={[{ value: NO_INITIAL, label: "Nenhum" }, ...options.map((o) => ({ value: o, label: o }))]}
            value={field.initial || NO_INITIAL}
            onChange={(v) => set({ initial: v === NO_INITIAL ? "" : v })}
          />
        ) : (
          <Input
            id={`${id}-initial`}
            maxLength={4000}
            className="pointer-coarse:h-11"
            value={field.initial ?? ""}
            onChange={(e) => set({ initial: e.target.value })}
          />
        )}
      </Field>
      <div className="flex items-center gap-2 pointer-coarse:min-h-11">
        <Checkbox id={`${id}-required`} checked={field.required} onCheckedChange={(required) => set({ required })} />
        <FieldLabel htmlFor={`${id}-required`}>Obrigatório</FieldLabel>
      </div>
      {error && <p className="text-sm text-muted-foreground">{error}</p>}
    </li>
  )
}

const NO_SUGGESTION = "none"

/** O que o playbook sugere. Quem usa só aproveita o que já poderia escolher. */
function Suggestions({
  playbook,
  repoError,
  onChange,
}: {
  playbook: Playbook
  repoError: string | null
  onChange: (to: Partial<Playbook>) => void
}) {
  const blueprints = useQuery({ queryKey: queryKeys.blueprints, queryFn: () => api.listBlueprints() })
  const agents = useQuery({ queryKey: queryKeys.agents, queryFn: () => api.listAgents() })
  const choices = (list: { value: string; label: string }[], value?: string) => [
    { value: NO_SUGGESTION, label: "Nenhum" },
    ...list,
    // O sugerido por outra pessoa segue na tela, mesmo que não exista mais.
    ...(value && !list.some((o) => o.value === value) ? [{ value, label: value }] : []),
  ]
  const pick = (v: string) => (v === NO_SUGGESTION ? undefined : v)
  return (
    <div role="group" aria-labelledby="playbook-suggestions" className="flex flex-col gap-3">
      <div className="flex max-w-[65ch] flex-col gap-1">
        <h3 id="playbook-suggestions" className="text-sm font-semibold">
          Sugestões (opcional)
        </h3>
        <p className="text-sm text-muted-foreground">
          Já vêm escolhidas ao criar uma sandbox, um gatilho ou um agendamento, e o agente também na sessão. Quem usa
          pode trocar, e elas não dão acesso a nada.
        </p>
      </div>
      <Field data-invalid={repoError ? true : undefined}>
        <FieldLabel htmlFor="playbook-repo">Repositório</FieldLabel>
        <Input
          id="playbook-repo"
          type="url"
          autoComplete="off"
          placeholder="https://gitlab.com/grupo/projeto.git"
          className="font-mono pointer-coarse:h-11"
          aria-invalid={repoError ? true : undefined}
          value={playbook.repoUrl ?? ""}
          onChange={(e) => onChange({ repoUrl: e.target.value || undefined })}
        />
        {repoError && <FieldError>{repoError}</FieldError>}
      </Field>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field>
          <FieldLabel htmlFor="playbook-blueprint">Blueprint</FieldLabel>
          <OptionSelect
            id="playbook-blueprint"
            options={choices(
              (blueprints.data ?? []).map((b) => ({ value: b.id, label: b.name })),
              playbook.blueprint
            )}
            value={playbook.blueprint || NO_SUGGESTION}
            onChange={(v) => onChange({ blueprint: pick(v) })}
          />
        </Field>
        <Field>
          <FieldLabel htmlFor="playbook-agent">Agente</FieldLabel>
          <OptionSelect
            id="playbook-agent"
            options={choices(
              (agents.data ?? []).filter((a) => a.enabled).map((a) => ({ value: a.id, label: agentLabel(a) })),
              playbook.agent
            )}
            value={playbook.agent || NO_SUGGESTION}
            onChange={(v) => onChange({ agent: pick(v) })}
          />
        </Field>
      </div>
    </div>
  )
}
