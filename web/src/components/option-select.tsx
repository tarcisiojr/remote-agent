import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"

export interface Option {
  value: string
  label: string
  /** Título sob o qual a opção aparece. */
  group?: string
  /** Por que não dá para escolhê-la; ela aparece desabilitada. */
  unavailable?: string
}

/** Escolha entre opções simples, na largura do campo. */
export function OptionSelect({
  id,
  label,
  describedBy,
  options,
  value,
  onChange,
  placeholder,
  autoFocus,
  disabled,
}: {
  id: string
  /** Para o campo sem rótulo visível. */
  label?: string
  describedBy?: string
  options: readonly Option[]
  value: string
  onChange: (value: string) => void
  placeholder?: string
  autoFocus?: boolean
  disabled?: boolean
}) {
  return (
    <Select items={[...options]} value={value} onValueChange={(v) => v !== null && onChange(v)} disabled={disabled}>
      <SelectTrigger
        id={id}
        aria-label={label}
        aria-describedby={describedBy}
        autoFocus={autoFocus}
        className="w-full pointer-coarse:h-11"
      >
        <SelectValue placeholder={placeholder} />
      </SelectTrigger>
      <SelectContent>
        {[...new Set(options.map((o) => o.group))].map((group) => (
          <SelectGroup key={group ?? ""}>
            {group && <SelectLabel>{group}</SelectLabel>}
            {options
              .filter((o) => o.group === group)
              .map((o) => (
                <SelectItem key={o.value} value={o.value} disabled={!!o.unavailable}>
                  {o.unavailable ? `${o.label} (${o.unavailable})` : o.label}
                </SelectItem>
              ))}
          </SelectGroup>
        ))}
      </SelectContent>
    </Select>
  )
}
