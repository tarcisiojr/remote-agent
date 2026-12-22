import type { FocusEventHandler, RefObject } from "react"
import { ChevronDownIcon, SearchIcon } from "lucide-react"

import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Input } from "@/components/ui/input"
import { Toggle, toggleVariants } from "@/components/ui/toggle"
import { cn } from "@/lib/utils"
import type { Criteria, StateFilter } from "./search"

const STATE_LABEL: Record<StateFilter, string> = {
  waiting: "Espera você",
  running: "Rodando",
  suspended: "Suspensas",
}

const CHIP = "h-6 px-2 text-xs font-normal text-muted-foreground pointer-coarse:h-11"
const CHIP_ON = "bg-sidebar-accent font-medium text-sidebar-accent-foreground"
const ITEM = "pointer-coarse:min-h-11"

interface SearchFieldProps {
  inputRef: RefObject<HTMLInputElement | null>
  criteria: Criteria
  onChange: (criteria: Criteria) => void
  /** Sessões que esperam a pessoa, no total: o filtro não muda este número. */
  waiting: number
  /** Id de quem usa, se a lista também tem sandboxes de outras pessoas. */
  mine: string | null
  onFocus: FocusEventHandler<HTMLInputElement>
}

/** Campo de busca e filtros, no topo da barra lateral. */
export function SearchField({ inputRef, criteria, onChange, waiting, mine, onFocus }: SearchFieldProps) {
  const waitingOn = criteria.state === "waiting"
  return (
    <div role="search" className="flex flex-col gap-2 px-4 pb-2">
      <div className="relative">
        <SearchIcon
          aria-hidden
          className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground"
        />
        <Input
          ref={inputRef}
          type="search"
          value={criteria.text}
          onChange={(e) => onChange({ ...criteria, text: e.target.value })}
          onFocus={onFocus}
          aria-label="Procurar sessões e sandboxes"
          placeholder="Procurar"
          autoComplete="off"
          spellCheck={false}
          // O "x" do navegador não segue o tema; "Limpar" e Esc fazem o mesmo.
          className="pl-8 [&::-webkit-search-cancel-button]:hidden"
        />
      </div>
      <div className="flex gap-1">
        <Toggle
          size="sm"
          variant="outline"
          className={cn(CHIP, "shrink-0", waitingOn && CHIP_ON)}
          pressed={waitingOn}
          onPressedChange={(on) => onChange({ ...criteria, state: on ? "waiting" : null })}
        >
          {STATE_LABEL.waiting}{" "}
          {waiting > 0 && <span className="font-medium text-foreground tabular-nums">{waiting}</span>}
        </Toggle>
        <FilterMenu criteria={criteria} onChange={onChange} mine={mine} />
      </div>
    </div>
  )
}

/** Os demais filtros. O botão mostra os que estão ligados, para a lista curta não surpreender. */
function FilterMenu({ criteria, onChange, mine }: Pick<SearchFieldProps, "criteria" | "onChange" | "mine">) {
  const on = [
    ...(criteria.state && criteria.state !== "waiting" ? [STATE_LABEL[criteria.state]] : []),
    ...(criteria.ownerId ? ["Minhas"] : []),
  ]
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={on.length > 0 ? `Filtros: ${on.join(", ")}` : "Filtros"}
        title={on.length > 0 ? on.join(", ") : undefined}
        className={cn(toggleVariants({ size: "sm", variant: "outline" }), CHIP, "min-w-0", on.length > 0 && CHIP_ON)}
      >
        {/* Dois nomes não cabem na largura da barra; o rótulo e o título trazem ambos. */}
        <span className="truncate">{on.length > 1 ? `${on.length} filtros` : (on[0] ?? "Filtros")}</span>
        <ChevronDownIcon aria-hidden className="size-3" />
      </DropdownMenuTrigger>
      <DropdownMenuContent className="w-52">
        <DropdownMenuRadioGroup
          value={criteria.state ?? "all"}
          onValueChange={(value: StateFilter | "all") =>
            onChange({ ...criteria, state: value === "all" ? null : value })
          }
        >
          <DropdownMenuLabel>Situação</DropdownMenuLabel>
          <DropdownMenuRadioItem className={ITEM} closeOnClick value="all">
            Todas
          </DropdownMenuRadioItem>
          {Object.entries(STATE_LABEL).map(([value, label]) => (
            <DropdownMenuRadioItem key={value} className={ITEM} closeOnClick value={value}>
              {label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
        {(mine || criteria.ownerId) && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuLabel>Dono</DropdownMenuLabel>
              <DropdownMenuCheckboxItem
                className={ITEM}
                closeOnClick
                checked={criteria.ownerId !== undefined}
                onCheckedChange={(checked) => onChange({ ...criteria, ownerId: checked && mine ? mine : undefined })}
              >
                Só as minhas
              </DropdownMenuCheckboxItem>
            </DropdownMenuGroup>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
