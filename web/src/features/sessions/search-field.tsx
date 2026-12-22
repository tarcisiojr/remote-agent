import type { FocusEventHandler, RefObject } from "react"
import { SearchIcon } from "lucide-react"

import { Input } from "@/components/ui/input"
import { Toggle } from "@/components/ui/toggle"
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import type { Criteria, StateFilter } from "./search"

const FILTERS: Array<{ value: StateFilter; label: string }> = [
  { value: "waiting", label: "Espera você" },
  { value: "running", label: "Rodando" },
  { value: "suspended", label: "Suspensas" },
]

const CHIP =
  "h-6 px-2 text-xs font-normal text-muted-foreground aria-pressed:bg-sidebar-accent aria-pressed:font-medium aria-pressed:text-sidebar-accent-foreground pointer-coarse:h-11 pointer-coarse:px-3"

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

/** Campo de busca e filtros curtos, no topo da barra lateral. */
export function SearchField({ inputRef, criteria, onChange, waiting, mine, onFocus }: SearchFieldProps) {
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
      <div className="flex flex-wrap gap-1">
        <ToggleGroup
          size="sm"
          variant="outline"
          // Os botões quebram linha junto com "Só as minhas".
          className="contents"
          aria-label="Filtrar por situação"
          value={criteria.state ? [criteria.state] : []}
          onValueChange={(value: string[]) => onChange({ ...criteria, state: (value[0] as StateFilter) ?? null })}
        >
          {FILTERS.map((f) => (
            <ToggleGroupItem key={f.value} value={f.value} className={CHIP}>
              {f.label}{" "}
              {f.value === "waiting" && waiting > 0 && (
                <span className="font-medium text-foreground tabular-nums">{waiting}</span>
              )}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
        {(mine || criteria.ownerId) && (
          <Toggle
            size="sm"
            variant="outline"
            className={CHIP}
            pressed={criteria.ownerId !== undefined}
            onPressedChange={(on) => onChange({ ...criteria, ownerId: on && mine ? mine : undefined })}
          >
            Só as minhas
          </Toggle>
        )}
      </div>
    </div>
  )
}
