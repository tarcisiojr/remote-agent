import type { ReactNode } from "react"

import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"

/** Um limite em número inteiro, com o que muda na prática. */
export function CountField({
  id,
  label,
  value,
  onChange,
  min = 1,
  max,
  children,
}: {
  id: string
  label: string
  value: number
  onChange: (value: number) => void
  /** Com 0, o zero tem sentido próprio, explicado no texto. */
  min?: number
  max: number
  children: ReactNode
}) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        id={id}
        type="number"
        inputMode="numeric"
        required
        min={min}
        max={max}
        className="max-w-28 tabular-nums pointer-coarse:h-11"
        value={min === 0 ? String(value) : value || ""}
        onChange={(e) => onChange(Math.trunc(Number(e.target.value)))}
      />
      <FieldDescription>{children}</FieldDescription>
    </Field>
  )
}
