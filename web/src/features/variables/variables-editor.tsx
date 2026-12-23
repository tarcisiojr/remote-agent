import { useId, useState } from "react"
import { useMutation } from "@tanstack/react-query"
import { PencilIcon, TriangleAlertIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { ConfirmDeleteButton } from "@/features/settings/confirm-delete-button"
import { toastError } from "@/lib/toast-error"
import { PLATFORM_CA, validateVariableName } from "./variable-name"

export interface VariableItem {
  /** Vazio na variável da pessoa que vale em todos os repositórios: o nome a identifica. */
  id: string
  name: string
  /** Vazio, vale em todos os repositórios. */
  repo: string
  /** Falso, o cofre não confirmou o valor. */
  hasValue?: boolean
  savedBy?: string
}

interface EditorActions {
  onSave: (variable: { name: string; value: string; repo: string }) => Promise<unknown>
  onRemove: (item: VariableItem) => Promise<unknown>
}

/** Em que repositório ela vale, como parte do nome acessível dos botões. */
const where = (repo: string) => (repo ? ` em ${repo}` : "")

/** As variáveis salvas de uma pessoa ou de um time. Os valores não voltam do cofre. */
export function VariableList({
  items,
  label,
  readOnly = false,
  canSave = true,
  onSave,
  onRemove,
}: EditorActions & {
  items: VariableItem[]
  label: string
  /** Só mostra os nomes. */
  readOnly?: boolean
  /** Falso, dá só para remover. */
  canSave?: boolean
}) {
  return (
    <ul aria-label={label} className="flex max-w-2xl flex-col divide-y divide-border border-y border-border">
      {items.map((item) => (
        <VariableRow
          key={`${item.repo} ${item.name}`}
          item={item}
          readOnly={readOnly}
          canSave={canSave}
          onSave={onSave}
          onRemove={onRemove}
        />
      ))}
    </ul>
  )
}

function VariableRow({
  item,
  readOnly,
  canSave,
  onSave,
  onRemove,
}: EditorActions & { item: VariableItem; readOnly: boolean; canSave: boolean }) {
  const { name, repo, savedBy, hasValue = true } = item
  const id = useId()
  const [editing, setEditing] = useState(false)
  // Fechado o formulário, o foco volta para o botão que o abriu.
  const [closed, setClosed] = useState(false)
  const [value, setValue] = useState("")
  const close = () => {
    setEditing(false)
    setClosed(true)
    setValue("")
  }
  const save = useMutation({
    mutationFn: () => onSave({ name, value, repo }),
    onSuccess: () => {
      toast.success(`${name} atualizada`, {
        description:
          "As sessões novas abrem com ele; as abertas continuam com o anterior. Se o segredo vazou, troque-o também no serviço que o criou.",
      })
      close()
    },
    onError: toastError("Não foi possível salvar"),
  })
  const remove = useMutation({
    mutationFn: () => onRemove(item),
    onError: toastError("Não foi possível remover"),
  })

  if (editing) {
    return (
      <li className="py-2.5">
        <form
          className="flex max-w-md flex-col gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            if (value) save.mutate()
          }}
          onKeyDown={(e) => e.key === "Escape" && close()}
        >
          <Field>
            <FieldLabel htmlFor={id} className="flex-wrap gap-x-1">
              Novo valor de <span className="font-mono break-all">{name}</span>
              {repo && <span className="font-normal break-all text-muted-foreground">em {repo}</span>}
            </FieldLabel>
            <SecretInput id={id} autoFocus value={value} onChange={setValue} />
          </Field>
          <div className="flex gap-2">
            <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!value || save.isPending}>
              {save.isPending && <Spinner data-icon="inline-start" />}
              Salvar
            </Button>
            <Button type="button" size="sm" variant="ghost" className="pointer-coarse:h-11" onClick={close}>
              Cancelar
            </Button>
          </div>
        </form>
      </li>
    )
  }
  return (
    <li className="flex items-center gap-3 py-1.5">
      <div className="flex min-w-0 flex-1 flex-col">
        <span className="font-mono text-sm break-all">{name}</span>
        <span className="text-xs text-muted-foreground">
          {repo ? (
            <>
              só em <span className="font-mono break-all">{repo}</span>
            </>
          ) : (
            "em todos os repositórios"
          )}
          {hasValue && savedBy && ` · valor salvo por ${savedBy}`}
        </span>
        {!hasValue && (
          <span className="flex items-center gap-1.5 text-xs text-foreground">
            <TriangleAlertIcon aria-hidden className="size-3.5 shrink-0" />
            {canSave && !readOnly
              ? "Sem valor: salve de novo. Até lá, nenhuma sandbox a recebe."
              : "Sem valor: nenhuma sandbox a recebe."}
          </span>
        )}
      </div>
      {!readOnly && (
        <div className="flex shrink-0 items-center gap-1">
          {canSave && (
            <Button
              variant="ghost"
              size="icon-sm"
              className="pointer-coarse:size-11"
              aria-label={`Editar ${name}${where(repo)}`}
              title="Trocar o valor"
              autoFocus={closed}
              onClick={() => setEditing(true)}
            >
              <PencilIcon />
            </Button>
          )}
          <ConfirmDeleteButton
            label={`Remover ${name}${where(repo)}`}
            title={`Remover ${name}?`}
            description="O valor é apagado do cofre, e as sessões novas abrem sem ele. As sessões já abertas continuam com o valor até terminar. Se alguém não pode mais usá-lo, troque-o também no serviço que o criou."
            confirmLabel="Remover"
            disabled={remove.isPending}
            onConfirm={() => remove.mutate()}
          />
        </div>
      )}
    </li>
  )
}

/** Um campo de segredo em que o navegador não põe nem guarda a senha de login. */
function SecretInput({
  id,
  value,
  autoFocus,
  onChange,
}: {
  id: string
  value: string
  autoFocus?: boolean
  onChange: (value: string) => void
}) {
  return (
    <Input
      id={id}
      type="password"
      // "off" não impede o navegador de pôr a senha de login aqui; "new-password" impede.
      autoComplete="new-password"
      autoFocus={autoFocus}
      data-1p-ignore
      data-lpignore="true"
      className="font-mono pointer-coarse:h-11"
      value={value}
      onChange={(e) => onChange(e.target.value)}
    />
  )
}

/** Guarda uma variável nova; com o nome de uma que já existe, troca o valor dela. */
export function NewVariableForm({
  initialName = "",
  autoFocus = false,
  onSave,
  onCancel,
}: Pick<EditorActions, "onSave"> & {
  initialName?: string
  /** Começa no nome: o formulário acabou de ser aberto. */
  autoFocus?: boolean
  onCancel?: () => void
}) {
  const id = useId()
  const [name, setName] = useState(initialName)
  const [value, setValue] = useState("")
  const [repo, setRepo] = useState("")
  const nameError = validateVariableName(name)
  const save = useMutation({
    mutationFn: () => onSave({ name, value, repo: repo.trim() }),
    onSuccess: () => {
      toast.success(`${name} salva`)
      setName("")
      setValue("")
      setRepo("")
    },
    onError: toastError("Não foi possível salvar"),
  })
  return (
    <form
      className="flex max-w-2xl flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (name && value && !nameError && !save.isPending) save.mutate()
      }}
    >
      <FieldGroup className="gap-4 sm:flex-row sm:items-start">
        <Field data-invalid={nameError ? true : undefined}>
          <FieldLabel htmlFor={`${id}-name`}>Nome</FieldLabel>
          <Input
            id={`${id}-name`}
            autoFocus={autoFocus}
            autoComplete="off"
            autoCapitalize="characters"
            spellCheck={false}
            data-1p-ignore
            data-lpignore="true"
            className="font-mono pointer-coarse:h-11"
            placeholder="NPM_TOKEN"
            value={name}
            onChange={(e) => setName(e.target.value.toUpperCase())}
            aria-invalid={nameError ? true : undefined}
          />
          {nameError && <FieldError>{nameError}</FieldError>}
          {name === PLATFORM_CA && (
            <FieldDescription>
              Quando a plataforma usa um certificado próprio, ela define este nome nas sandboxes, e o seu valor não
              vale.
            </FieldDescription>
          )}
        </Field>
        <Field>
          <FieldLabel htmlFor={`${id}-value`}>Valor</FieldLabel>
          <SecretInput id={`${id}-value`} autoFocus={!!initialName} value={value} onChange={setValue} />
        </Field>
      </FieldGroup>
      <Field>
        <FieldLabel htmlFor={`${id}-repo`}>
          Repositório <span className="font-normal text-muted-foreground">(opcional)</span>
        </FieldLabel>
        <Input
          id={`${id}-repo`}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          inputMode="url"
          className="font-mono pointer-coarse:h-11"
          placeholder="gitlab.example.com/acme/api"
          aria-describedby={`${id}-repo-help`}
          value={repo}
          onChange={(e) => setRepo(e.target.value)}
        />
        <FieldDescription id={`${id}-repo-help`}>
          Só as sandboxes criadas com ele recebem a variável. Vazio, vale em todos.
        </FieldDescription>
      </Field>
      <div className="flex gap-2">
        <Button
          type="submit"
          className="pointer-coarse:h-11"
          disabled={!name || !value || !!nameError || save.isPending}
        >
          {save.isPending && <Spinner data-icon="inline-start" />}
          Salvar
        </Button>
        {onCancel && (
          <Button type="button" variant="ghost" className="pointer-coarse:h-11" onClick={onCancel}>
            Cancelar
          </Button>
        )}
      </div>
    </form>
  )
}
