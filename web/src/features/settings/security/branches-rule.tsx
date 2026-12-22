import { useId, useRef, useState } from "react"
import { XIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import type { Setting } from "@/lib/api"
import { RuleRow } from "./rule-row"

/** Os outros branches protegidos. O time soma os dele aos da organização. */
export function BranchesRule({
  setting,
  own,
  help,
  editable,
  disabled,
  onAdd,
  onRemove,
}: {
  setting: Setting<string[]>
  /** Os que este nível escolheu, e só ele tira. */
  own: string[]
  help: string
  editable: boolean
  disabled: boolean
  /** Diz se foi gravado: só então o campo esvazia. */
  onAdd: (branch: string) => Promise<boolean>
  /** field é o campo que recebe o foco: o botão some com o branch. */
  onRemove: (branch: string, field: HTMLElement | null) => void
}) {
  const id = useId()
  const field = useRef<HTMLInputElement>(null)
  const [text, setText] = useState("")
  const branch = text.trim()
  const known = setting.value.includes(branch)
  return (
    <RuleRow
      label="Outros branches protegidos"
      htmlFor={editable ? id : undefined}
      help={help}
      origin={setting.value.length > 0 ? setting.origin : undefined}
    >
      {setting.value.length === 0 && <p className="text-sm text-muted-foreground">Nenhum</p>}
      {setting.value.length > 0 && (
        <ul aria-label="Branches protegidos" className="flex flex-col">
          {setting.value.map((b) => (
            <li key={b} className="flex min-h-8 items-center justify-between gap-2 pointer-coarse:min-h-11">
              <span className="min-w-0 font-mono text-xs break-all">{b}</span>
              {editable && own.includes(b) && (
                <Button
                  variant="ghost"
                  size="icon-sm"
                  className="shrink-0 pointer-coarse:size-11"
                  aria-label={`Tirar ${b}`}
                  title="Tirar"
                  disabled={disabled}
                  onClick={() => onRemove(b, field.current)}
                >
                  <XIcon />
                </Button>
              )}
              {editable && !own.includes(b) && (
                <span className="shrink-0 text-xs text-muted-foreground">da organização</span>
              )}
            </li>
          ))}
        </ul>
      )}
      {editable && (
        <form
          className="flex gap-2"
          onSubmit={async (e) => {
            e.preventDefault()
            if (branch && !known && !disabled && (await onAdd(branch))) setText("")
          }}
        >
          <Input
            id={id}
            ref={field}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            maxLength={200}
            placeholder="ex.: hotfix/*"
            className="min-w-0 flex-1 font-mono pointer-coarse:h-11"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
          <Button
            type="submit"
            variant="outline"
            className="pointer-coarse:h-11"
            disabled={!branch || known || disabled}
          >
            Proteger
          </Button>
        </form>
      )}
    </RuleRow>
  )
}
