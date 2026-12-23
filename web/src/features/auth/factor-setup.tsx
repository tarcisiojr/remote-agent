import { useState, type ReactNode } from "react"

import { Button } from "@/components/ui/button"
import { FieldGroup } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import type { NewFactor } from "@/lib/api"
import { copyText } from "@/features/settings/copy-row"
import { CodeField, codeReady } from "./code-field"
import { QRCode } from "./qr-code"

/** Levar a chave ao aplicativo e provar, com um código, que ela chegou lá. */
export function FactorSetup({
  factor,
  confirmLabel,
  pending,
  error,
  again,
  children,
  onConfirm,
  onCancel,
}: {
  factor: NewFactor
  confirmLabel: string
  pending: boolean
  error?: Error | null
  /** Já houve outra chave antes desta, que o aplicativo pode ter guardado. */
  again?: boolean
  /** Outras escolhas, antes de confirmar. */
  children?: ReactNode
  onConfirm: (code: string) => void
  onCancel?: () => void
}) {
  const [code, setCode] = useState("")
  const ready = codeReady(code)
  return (
    <form
      className="max-w-sm"
      aria-label="Ligar o segundo fator"
      onSubmit={(e) => {
        e.preventDefault()
        if (ready && !pending) onConfirm(code)
      }}
    >
      <FieldGroup>
        <p className="text-sm text-muted-foreground">
          Num aplicativo de códigos, como o Google Authenticator, o Aegis ou o do seu gerenciador de senhas, leia este
          QR code. Depois digite o código que ele mostrar.
        </p>
        {again && (
          <p className="text-sm">
            Esta é uma chave nova. Se o aplicativo já guardou a anterior, apague-a dele: os códigos dela não servem.
          </p>
        )}
        <QRCode value={factor.uri} label="QR code com a chave do segundo fator" />
        {/* No próprio celular não há como ler a tela: o sistema oferece o aplicativo. */}
        <Button
          variant="outline"
          className="hidden h-11 pointer-coarse:inline-flex"
          nativeButton={false}
          render={<a href={factor.uri} />}
        >
          Abrir no aplicativo deste aparelho
        </Button>
        <div className="flex flex-col items-start gap-1.5 text-sm">
          <span className="text-muted-foreground">Sem como ler? Digite esta chave no aplicativo:</span>
          {/* Em grupos de quatro, para digitar; copiada, vai inteira. */}
          <code className="rounded-md bg-muted px-2 py-1 font-mono text-xs break-words">
            {factor.secret.match(/.{1,4}/g)?.join(" ")}
          </code>
          <Button
            type="button"
            variant="link"
            size="sm"
            className="h-auto p-0 pointer-coarse:min-h-11"
            onClick={() => void copyText(factor.secret, "Chave do segundo fator")}
          >
            Copiar a chave
          </Button>
        </div>
        <CodeField id="factor-code" value={code} onChange={setCode} error={error} />
        {children}
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready || pending}>
            {pending && <Spinner data-icon="inline-start" />}
            {confirmLabel}
          </Button>
          {onCancel && (
            <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onCancel}>
              Cancelar
            </Button>
          )}
        </div>
      </FieldGroup>
    </form>
  )
}
