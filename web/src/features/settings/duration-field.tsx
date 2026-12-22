import type { ReactNode } from "react"

import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import type { DurationOption } from "./limits"

interface DurationFieldProps {
  id: string
  label: string
  value: number
  onChange: (value: number) => void
  options: DurationOption[]
  disabled?: boolean
  /** O que muda na prática. */
  children: ReactNode
}

export function DurationField({ id, label, value, onChange, options, disabled, children }: DurationFieldProps) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Select items={options} value={String(value)} onValueChange={(v) => v && onChange(Number(v))} disabled={disabled}>
        <SelectTrigger id={id} className="w-full max-w-56 pointer-coarse:h-11">
          <SelectValue />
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
      <FieldDescription>{children}</FieldDescription>
    </Field>
  )
}
