import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"

interface Option {
  value: string
  label: string
}

/** Escolha entre opções simples, na largura do campo. */
export function OptionSelect({
  id,
  label,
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
  options: readonly Option[]
  value: string
  onChange: (value: string) => void
  placeholder?: string
  autoFocus?: boolean
  disabled?: boolean
}) {
  return (
    <Select items={[...options]} value={value} onValueChange={(v) => v !== null && onChange(v)} disabled={disabled}>
      <SelectTrigger id={id} aria-label={label} autoFocus={autoFocus} className="w-full pointer-coarse:h-11">
        <SelectValue placeholder={placeholder} />
      </SelectTrigger>
      <SelectContent>
        <SelectGroup>
          {options.map((o) => (
            <SelectItem key={o.value} value={o.value}>
              {o.label}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  )
}
