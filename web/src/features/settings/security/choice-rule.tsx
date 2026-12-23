import { useId, type ReactNode } from "react"

import { OptionSelect } from "@/components/option-select"
import type { Setting } from "@/lib/api"
import { RuleRow } from "./rule-row"

const INHERIT = "inherit"

/** O nome no meio de uma frase: "256 KB" continua como é. */
const inText = (name: string) => name.charAt(0).toLowerCase() + name.slice(1)

/** Uma regra com poucos valores. O primeiro da lista de escolhas é sempre seguir o nível de cima. */
export function ChoiceRule<T extends string | boolean | number>({
  label,
  help,
  names,
  setting,
  above,
  aboveIs,
  options,
  chosen,
  disabled,
  note,
  onChoose,
}: {
  label: string
  help: ReactNode
  /** Como cada valor aparece. */
  names: (value: T) => string
  /** O que vale agora. */
  setting: Setting<T>
  /** O que valeria sem escolha neste nível, e de quem é. */
  above: T
  aboveIs: string
  /** O que este nível pode escolher; ausente, a pessoa só lê. */
  options?: readonly T[]
  chosen?: T
  disabled?: boolean
  note?: string
  onChoose: (value: T | undefined) => void
}) {
  const id = useId()
  if (!options) {
    return (
      <RuleRow label={label} help={help} origin={setting.origin} note={note}>
        <p className="text-sm">{names(setting.value)}</p>
      </RuleRow>
    )
  }
  const own = chosen !== undefined && options.includes(chosen) && chosen !== above
  const idle = chosen !== undefined && !options.includes(chosen) && chosen !== above
  return (
    <RuleRow
      label={label}
      htmlFor={id}
      help={help}
      origin={setting.origin}
      note={idle ? `A escolha guardada, “${inText(names(chosen))}”, não tem efeito hoje.` : note}
    >
      <OptionSelect
        id={id}
        disabled={disabled}
        options={[
          { value: INHERIT, label: `${aboveIs} (${inText(names(above))})` },
          ...options.filter((o) => o !== above).map((o) => ({ value: String(o), label: names(o) })),
        ]}
        value={own ? String(chosen) : INHERIT}
        onChange={(v) => onChoose(options.find((o) => String(o) === v))}
      />
    </RuleRow>
  )
}
