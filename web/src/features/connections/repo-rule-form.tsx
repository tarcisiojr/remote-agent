import { useId, useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient, type QueryKey } from "@tanstack/react-query"
import { PlusIcon, XIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { ApiError, type Connection, type RepoRule, type RepoRuleChange } from "@/lib/api/types"
import { queryKeys } from "@/lib/query-keys"
import { addEntry, ALL_REPOS, NO_REPOS, parseRepoEntry, repoName, sameRule } from "@/lib/repo-rule"
import { toastError } from "@/lib/toast-error"
import { entryOptions, RepoPath, RepoSearch } from "./repo-search"

/** O que a pessoa precisa saber antes de confiar na lista. */
const DIRECT =
  "O acesso direto da sandbox a um servidor, sem passar pela plataforma, depende dos destinos de rede liberados."
const LEVEL_LIMIT =
  "Vale para abrir trabalho e para o git que passa pela plataforma: o da sandbox com repositório, no servidor dele, se " +
  "o dono tem uma conta lá. Nesse caso, dependências públicas do mesmo servidor também precisam estar na lista. " +
  DIRECT
const ACCOUNT_LIMIT =
  "Vale onde a conta é usada. Repositórios públicos do mesmo servidor ainda podem ser lidos de dentro da sandbox, sem " +
  `ela: quem limita isso são as listas da organização e do time. ${DIRECT}`

interface RepoRuleFormProps<T> {
  /** A lista em vigor. */
  rule: RepoRule
  /** O que "todos" quer dizer neste nível. */
  allLabel: string
  /** Não oferece "todos", a não ser que já seja a lista em vigor. */
  onlyList?: boolean
  /** A lista só aceita repositórios, sem grupos: os que quem salva administra. */
  byRepo?: boolean
  /** O que dizer antes de salvar. */
  notice?: ReactNode
  /** A pessoa abriu isto para escolher: a busca já recebe o foco. */
  autoFocus?: boolean
  /** Contas em que procurar. */
  accounts: Connection[]
  /** Servidor da lista de uma conta; sem ele, a entrada diz o servidor. */
  host?: string
  impact: (rule: RepoRule) => Promise<T>
  renderImpact: (impact: T) => ReactNode
  save: (change: RepoRuleChange) => Promise<unknown>
  /** Onde a lista em vigor está guardada: relida depois de salvar ou de outra pessoa mudá-la. */
  queryKey: QueryKey
  /** Fecha o formulário, onde ele abre por um botão. */
  onCancel?: () => void
}

/**
 * Escolhe entre todos os repositórios e uma lista, e mostra o que pararia antes
 * de salvar. Se a lista em vigor muda, recomeça dela; relê-la igual não perde o
 * que a pessoa está escrevendo.
 */
export function RepoRuleForm<T>(props: RepoRuleFormProps<T>) {
  return <RuleForm key={JSON.stringify(props.rule)} {...props} />
}

function RuleForm<T>({
  rule,
  allLabel,
  onlyList = false,
  byRepo = false,
  notice,
  autoFocus = false,
  accounts,
  host,
  impact,
  renderImpact,
  save,
  queryKey,
  onCancel,
}: RepoRuleFormProps<T>) {
  const id = useId()
  const queryClient = useQueryClient()
  const [draft, setDraft] = useState(rule)
  const [text, setText] = useState("")
  const [error, setError] = useState("")
  const typed = draft.all ? "" : text.trim()
  const changed = !sameRule(draft, rule)
  const closes = changed && !draft.all
  const lost = useQuery({
    queryKey: ["repo-impact", id, draft],
    queryFn: () => impact(draft),
    enabled: closes,
    // O que usa os repositórios muda sem passar por aqui.
    staleTime: 0,
  })
  const reload = () =>
    Promise.all(
      [queryKey, queryKeys.connections, queryKeys.triggers, queryKeys.schedules].map((queryKey) =>
        queryClient.invalidateQueries({ queryKey })
      )
    )
  const saving = useMutation({
    mutationFn: (next: RepoRule) => save({ ...next, previous: rule }),
    onSuccess: async () => {
      await reload()
      toast.success("Repositórios alterados")
      onCancel?.()
    },
    onError: async (err) => {
      toastError("Não foi possível salvar os repositórios")(err)
      if (err instanceof ApiError && err.status === 409) await reload()
    },
  })
  /** Põe na lista o que foi digitado; null, com o erro na tela, se não é uma entrada. */
  const add = (value: string): RepoRule | null => {
    const entry = parseRepoEntry(value, host)
    if (entry && byRepo && entry.split("/").length !== 3) {
      setError("Diga o repositório inteiro, como acme/api. Esta conta não aceita grupos.")
      return null
    }
    if (!entry) {
      setError(
        host
          ? `Diga o grupo ou o repositório de ${host}, como acme ou acme/api.`
          : "Comece pelo servidor, como gitlab.example.com/acme ou github.com/acme/api."
      )
      return null
    }
    const next = { all: false, only: addEntry(draft.only, entry) }
    setDraft(next)
    setText("")
    setError("")
    return next
  }
  // O texto digitado só libera: o que já se mostrou que para continua sendo o máximo.
  const ready = (changed || typed !== "") && (!closes || lost.isSuccess) && !saving.isPending
  const submit = () => {
    if (!ready) return
    // Sem barra, pode ser só um termo da busca, que viraria um grupo inteiro.
    if (typed && !repoName(typed).includes("/")) {
      setError(`Adicione “${typed}” à lista ou limpe o campo antes de salvar.`)
      return
    }
    const next = typed ? add(typed) : draft
    if (next && !sameRule(next, rule)) saving.mutate(next)
  }
  return (
    <form
      className="flex max-w-md flex-col gap-4"
      aria-label="Repositórios liberados"
      onSubmit={(e) => {
        e.preventDefault()
        submit()
      }}
    >
      {onlyList && !rule.all ? (
        <p className="text-sm text-muted-foreground">{ACCOUNT_LIMIT}</p>
      ) : (
        <Field>
          <FieldLabel htmlFor={`${id}-kind`}>Repositórios em que os agentes trabalham</FieldLabel>
          <OptionSelect
            id={`${id}-kind`}
            options={[
              { value: "all", label: allLabel },
              { value: "only", label: "Só estes" },
            ]}
            value={draft.all ? "all" : "only"}
            onChange={(v) => setDraft(v === "all" ? ALL_REPOS : rule.all ? NO_REPOS : rule)}
          />
          {!draft.all && <FieldDescription>{host ? ACCOUNT_LIMIT : LEVEL_LIMIT}</FieldDescription>}
        </Field>
      )}
      {!draft.all && (
        <EntryList
          id={`${id}-entry`}
          only={draft.only}
          onChange={(only) => setDraft({ all: false, only })}
          text={text}
          onText={(t) => {
            setText(t)
            setError("")
          }}
          error={error}
          onAdd={add}
          accounts={accounts}
          host={host}
          byRepo={byRepo}
          autoFocus={autoFocus || rule.all}
        />
      )}
      <div aria-live="polite" className="text-sm empty:hidden">
        {closes &&
          (lost.isPending ? (
            <Skeleton className="h-5 w-full" />
          ) : lost.isError ? (
            <FieldError className="first-letter:uppercase">{lost.error.message}</FieldError>
          ) : (
            renderImpact(lost.data)
          ))}
      </div>
      {(changed || typed !== "") && notice}
      {(changed || typed !== "" || onCancel) && (
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready}>
            {saving.isPending && <Spinner data-icon="inline-start" />}
            Salvar repositórios
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => {
              if (onCancel) return onCancel()
              setDraft(rule)
              setText("")
              setError("")
            }}
          >
            Cancelar
          </Button>
        </div>
      )}
    </form>
  )
}

function EntryList({
  id,
  only,
  onChange,
  text,
  onText,
  error,
  onAdd,
  accounts,
  host,
  byRepo,
  autoFocus,
}: {
  id: string
  only: string[]
  onChange: (only: string[]) => void
  /** O que está digitado e ainda não foi para a lista. */
  text: string
  onText: (text: string) => void
  error: string
  onAdd: (text: string) => void
  accounts: Connection[]
  host?: string
  byRepo: boolean
  autoFocus: boolean
}) {
  return (
    <>
      <Field data-invalid={error ? true : undefined}>
        <FieldLabel htmlFor={id}>Adicionar repositório{!byRepo && " ou grupo"}</FieldLabel>
        <div className="flex gap-2">
          <RepoSearch
            id={id}
            className="font-mono"
            placeholder={byRepo ? "acme/api" : host ? "acme ou acme/api" : "gitlab.example.com/acme"}
            autoFocus={autoFocus}
            aria-invalid={error ? true : undefined}
            aria-describedby={`${id}-help`}
            value={text}
            onChange={onText}
            // O resultado diz o servidor, mesmo que o nome dele não tenha ponto.
            onPick={(o) => onAdd(`https://${o.value}`)}
            onKeyDown={(e) => {
              if (e.key !== "Enter") return
              // Enter acrescenta à lista; salvar é outro passo.
              e.preventDefault()
              if (text.trim()) onAdd(text)
            }}
            accounts={accounts}
            options={entryOptions(only, text)}
          />
          <Button
            type="button"
            variant="outline"
            className="pointer-coarse:h-11"
            disabled={!text.trim()}
            onClick={() => onAdd(text)}
          >
            <PlusIcon data-icon="inline-start" />
            Adicionar
          </Button>
        </div>
        {error ? (
          <FieldError id={`${id}-help`}>{error}</FieldError>
        ) : (
          <FieldDescription id={`${id}-help`}>
            {byRepo
              ? "Só entram os que você administra e em que o App está instalado."
              : "Um grupo libera tudo o que está dentro dele."}
          </FieldDescription>
        )}
      </Field>
      {only.length === 0 ? (
        <p className="text-sm text-muted-foreground">Lista vazia: nenhum repositório é liberado.</p>
      ) : (
        <ul
          aria-label="Repositórios da lista"
          className="flex max-h-72 flex-col divide-y divide-border overflow-y-auto border-y border-border"
        >
          {only.map((entry) => (
            <li key={entry} className="flex items-center gap-2 py-1">
              <span className="min-w-0 flex-1 font-mono text-xs">
                <RepoPath path={entry} />
              </span>
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                className="pointer-coarse:size-11"
                aria-label={`Tirar ${entry} da lista`}
                title="Tirar da lista"
                onClick={() => onChange(only.filter((e) => e !== entry))}
              >
                <XIcon />
              </Button>
            </li>
          ))}
        </ul>
      )}
    </>
  )
}
