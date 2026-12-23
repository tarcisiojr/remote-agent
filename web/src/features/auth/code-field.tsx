import { useState } from "react"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { ApiError } from "@/lib/api"

/** Quantos dígitos tem um código do aplicativo, igual ao do servidor. */
const DIGITS = 6

/** Diz se já dá para enviar: o servidor tira espaços e traços. */
export const codeReady = (code: string) => code.replace(/[\s-]/g, "").length >= DIGITS

/** Se o erro é do código, e não da senha pedida junto: o limite de tentativas é dos dois. */
export const isCodeError = (err: unknown) => err instanceof ApiError && err.code === "wrong_code"

function errorText(err: Error, recovering: boolean): string {
  if (!isCodeError(err)) return err.message
  return recovering
    ? "Código de recuperação incorreto ou já usado. Cada um serve uma vez: tente outro dos que você guardou."
    : "Código incorreto ou já usado. Espere o próximo. Se continuar, confira se a hora do celular está no automático."
}

/** O código do segundo fator: o do aplicativo ou, com `recovery`, um de recuperação. */
export function CodeField({
  id,
  value,
  onChange,
  error,
  recovery,
  autoFocus,
  onSwitch,
}: {
  id: string
  value: string
  onChange: (code: string) => void
  error?: Error | null
  /** Oferece trocar para um código de recuperação. */
  recovery?: boolean
  autoFocus?: boolean
  /** A pessoa trocou de tipo de código: o erro do outro não vale para este. */
  onSwitch?: () => void
}) {
  const [recovering, setRecovering] = useState(false)
  const errorId = `${id}-error`
  return (
    <Field data-invalid={!!error}>
      <FieldLabel htmlFor={id}>{recovering ? "Código de recuperação" : "Código do aplicativo"}</FieldLabel>
      <Input
        key={String(recovering)}
        id={id}
        className="font-mono pointer-coarse:h-11"
        // O celular oferece o código sozinho, e abre o teclado certo.
        autoComplete={recovering ? "off" : "one-time-code"}
        inputMode={recovering ? "text" : "numeric"}
        autoCapitalize="none"
        spellCheck={false}
        autoFocus={autoFocus || recovering}
        aria-invalid={!!error}
        aria-describedby={error ? errorId : undefined}
        value={value}
        onChange={(e) => onChange(e.target.value)}
      />
      {error && (
        <FieldError id={errorId} className="first-letter:uppercase">
          {errorText(error, recovering)}
        </FieldError>
      )}
      {recovering && <FieldDescription>Um dos que você guardou ao ligar. Cada um serve uma vez.</FieldDescription>}
      {recovery && (
        <Button
          type="button"
          variant="link"
          size="sm"
          className="h-auto justify-start p-0 text-left whitespace-normal pointer-coarse:min-h-11"
          onClick={() => {
            setRecovering((v) => !v)
            onChange("")
            onSwitch?.()
          }}
        >
          {recovering ? "Usar o código do aplicativo" : "Perdi o celular: usar um código de recuperação"}
        </Button>
      )}
    </Field>
  )
}
