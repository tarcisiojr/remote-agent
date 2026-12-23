import { Fragment, useRef, useState, type ComponentProps } from "react"
import { Autocomplete } from "@base-ui/react/autocomplete"

import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import type { Connection } from "@/lib/api/types"
import { covers, isAddress } from "@/lib/repo-rule"
import { hostOf } from "@/lib/scm"
import { cn } from "@/lib/utils"
import { useSandboxAccounts } from "./use-connections"
import { useRepoSearch, type RepoSearchState } from "./use-repo-search"

/** O que dá para escolher na lista de sugestões. */
export interface RepoOption {
  /** O que vai para o campo. */
  value: string
  name: string
  /** À direita, o que distingue a opção; com `disabled`, por que não dá para escolher. */
  note?: string
  disabled?: boolean
}

interface RepoSearchProps extends Omit<ComponentProps<typeof Input>, "value" | "onChange"> {
  value: string
  onChange: (text: string) => void
  onPick: (option: RepoOption) => void
  /** Contas em que procurar. */
  accounts: Connection[]
  teamId?: string
  /** As opções de um resultado, na ordem em que aparecem. */
  options: (search: RepoSearchState) => RepoOption[]
}

/**
 * Campo de repositório com sugestões das contas da pessoa. O texto digitado vale
 * sempre: a busca só poupa a digitação, e falhar nela não impede nada.
 */
export function RepoSearch({
  value,
  onChange,
  onPick,
  accounts,
  teamId,
  options,
  onKeyDown,
  ...input
}: RepoSearchProps) {
  const [open, setOpen] = useState(false)
  const highlighted = useRef(false)
  // O texto mais novo, para a lista não reabrir quando quem usa o campo o esvazia.
  const typed = useRef(value)
  // Com um servidor só, repeti-lo em cada linha não ajuda a escolher.
  const hosts = new Set(accounts.map((c) => hostOf(c.baseUrl)))
  const label = (name: string) => (hosts.size === 1 ? name.slice(name.indexOf("/") + 1) : name)
  const search = useRepoSearch(value, { accounts, teamId, enabled: open })
  const items = options(search)
  return (
    <Autocomplete.Root
      items={items}
      // Quem filtra é o servidor de código.
      mode="none"
      value={value}
      itemToStringValue={(o: RepoOption) => o.value}
      onValueChange={(text, { reason }) => {
        const picked = reason === "item-press" ? items.find((o) => o.value === text) : undefined
        if (picked) {
          onPick(picked)
          return
        }
        typed.current = text
        if (isAddress(text)) setOpen(false)
        onChange(text)
      }}
      open={open && search.searches}
      onOpenChange={(next) => setOpen(next && !isAddress(typed.current))}
      openOnInputClick
      onItemHighlighted={(item) => {
        highlighted.current = item !== undefined
      }}
    >
      <Autocomplete.Input
        render={<Input />}
        autoCapitalize="none"
        autoComplete="off"
        spellCheck={false}
        {...input}
        onKeyDown={(e) => {
          // Com uma sugestão em destaque, Enter a escolhe; o resto é de quem usa o campo.
          if (e.key === "Enter") {
            if (highlighted.current) return
            setOpen(false)
          }
          onKeyDown?.(e)
        }}
      />
      <Autocomplete.Portal>
        <Autocomplete.Positioner className="isolate z-50" sideOffset={4} align="start">
          <Autocomplete.Popup
            data-slot="repo-search"
            className="flex max-h-[min(var(--available-height),20rem)] w-(--anchor-width) min-w-72 flex-col overflow-y-auto overscroll-contain rounded-lg bg-popover p-1 text-sm text-popover-foreground shadow-md ring-1 ring-foreground/10"
          >
            <Autocomplete.List>
              {items.map((o) => (
                <Autocomplete.Item
                  key={o.value}
                  value={o}
                  disabled={o.disabled}
                  className="flex min-h-7 cursor-default items-center gap-2 rounded-md px-1.5 py-1 outline-hidden select-none data-highlighted:bg-accent data-highlighted:text-accent-foreground pointer-coarse:min-h-11 data-disabled:text-muted-foreground"
                >
                  <span className="min-w-0 flex-1 font-mono text-xs">
                    <RepoPath path={label(o.name)} />
                  </span>
                  {o.note && <span className="shrink-0 text-xs text-muted-foreground">{o.note}</span>}
                </Autocomplete.Item>
              ))}
              {search.hasMore && !search.pending && (
                <Autocomplete.Item
                  value={{ value: "", name: "" }}
                  className="flex min-h-7 cursor-default items-center gap-2 rounded-md px-1.5 py-1 text-xs font-medium outline-hidden select-none data-highlighted:bg-accent data-highlighted:text-accent-foreground pointer-coarse:min-h-11"
                  onClick={(e) => {
                    // Não é uma escolha: a lista continua aberta e o campo, como estava.
                    e.preventBaseUIHandler()
                    if (!search.loadingMore) search.loadMore()
                  }}
                >
                  {search.loadingMore && <Spinner />}
                  {search.onlyFailures ? "Tentar de novo" : "Mostrar mais"}
                </Autocomplete.Item>
              )}
            </Autocomplete.List>
            <SearchStatus search={search} empty={items.length === 0} partial={accounts.some((c) => c.teamId)} />
          </Autocomplete.Popup>
        </Autocomplete.Positioner>
      </Autocomplete.Portal>
    </Autocomplete.Root>
  )
}

/** Quebra a linha nas barras antes de quebrar um nome no meio. */
export function RepoPath({ path }: { path: string }) {
  return (
    <span className="wrap-anywhere">
      {path.split("/").map((part, i) => (
        <Fragment key={i}>
          {i > 0 && (
            <>
              /<wbr />
            </>
          )}
          {part}
        </Fragment>
      ))}
    </span>
  )
}

/** `partial`: a conta de um time mostra só parte do que alcança, e não avisa do resto. */
function SearchStatus({ search, empty, partial }: { search: RepoSearchState; empty: boolean; partial: boolean }) {
  const { pending, failures, hasMore, cut } = search
  const none = empty && failures.length === 0 && !pending
  const hint = partial && !empty && !pending
  return (
    <Autocomplete.Status
      className={cn(
        "text-xs text-muted-foreground",
        (pending || none || hint || failures.length > 0) && "p-1.5",
        // Numa lista comprida, a dica não pode ficar no fim da rolagem.
        hint && "sticky -bottom-1 bg-popover"
      )}
    >
      {pending && (
        <span className="flex items-center gap-2">
          <Spinner />
          Procurando…
        </span>
      )}
      {none &&
        (hasMore
          ? "Nada nesta parte da lista."
          : cut
            ? "Nada entre os primeiros mil repositórios da instalação. Cole o endereço do repositório."
            : "Nenhum repositório encontrado. Você pode digitar o endereço.")}
      {hint &&
        (cut
          ? "A instalação tem repositórios demais, e nem todos aparecem. Cole o endereço do que falta."
          : "Não está na lista? Cole o endereço do repositório.")}
      {!pending &&
        failures.map((f, i) => (
          <span key={i} className="block break-words">
            Não deu para procurar em {f.name}: {f.message}. Digite o endereço.
          </span>
        ))}
    </Autocomplete.Status>
  )
}

/** URL do repositório de um recurso, com as sugestões das contas que ele pode usar. */
export function RepoUrlInput({
  value,
  onChange,
  teamId,
  className,
  ...input
}: Omit<ComponentProps<typeof Input>, "value" | "onChange"> & {
  value: string
  onChange: (url: string) => void
  teamId?: string
}) {
  const accounts = useSandboxAccounts(teamId)
  return (
    <RepoSearch
      {...input}
      className={cn("font-mono", className)}
      value={value}
      onChange={onChange}
      onPick={(o) => onChange(o.value)}
      accounts={accounts}
      teamId={teamId}
      options={({ found, pending }) =>
        pending
          ? []
          : found.map((r) => ({
              value: r.url,
              name: r.name,
              disabled: !r.allowed,
              note: r.allowed ? undefined : "Não liberado",
            }))
      }
    />
  )
}

/** Repositórios e grupos para pôr numa lista; o que ela já alcança aparece como tal. */
export function entryOptions(only: string[], text: string) {
  return ({ found, pending }: RepoSearchState): RepoOption[] => {
    if (pending) return []
    const term = text.trim().toLowerCase()
    const groups = new Set<string>()
    for (const { name } of found) {
      const parent = name.slice(0, name.lastIndexOf("/"))
      // Só o grupo que a pessoa está procurando, para não encher a lista.
      if (term && parent.includes("/") && parent.toLowerCase().includes(term)) groups.add(parent)
    }
    const option = (name: string, note?: string): RepoOption => {
      const listed = only.some((entry) => covers(entry, name))
      return { value: name, name, disabled: listed, note: listed ? "Na lista" : note }
    }
    return [...[...groups].map((g) => option(g, "Grupo inteiro")), ...found.map((r) => option(r.name))]
  }
}
