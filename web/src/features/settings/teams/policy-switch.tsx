import { useId } from "react"

import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Switch } from "@/components/ui/switch"

/** Uma regra que se liga ou desliga, salva na hora. */
export function PolicySwitch({
  label,
  checked,
  disabled,
  help,
  onChange,
}: {
  label: string
  checked: boolean
  disabled: boolean
  help: string
  onChange: (on: boolean) => void
}) {
  const id = useId()
  return (
    <Field orientation="horizontal" className="max-w-[65ch]">
      <FieldContent>
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        <FieldDescription>{help}</FieldDescription>
      </FieldContent>
      <Switch id={id} checked={checked} disabled={disabled} onCheckedChange={onChange} />
    </Field>
  )
}
