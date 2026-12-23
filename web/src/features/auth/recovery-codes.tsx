import { useEffect, useRef } from "react"
import { CopyIcon, DownloadIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { copyText } from "@/features/settings/copy-row"

/** Os códigos de recuperação, na única vez em que aparecem. */
export function RecoveryCodes({ codes, done, onDone }: { codes: string[]; done: string; onDone: () => void }) {
  const text = codes.join("\n")
  const title = useRef<HTMLHeadingElement>(null)
  useEffect(() => title.current?.focus(), [])
  // Fechar ou recarregar a página os perderia: o navegador pergunta antes.
  useEffect(() => {
    const ask = (e: BeforeUnloadEvent) => e.preventDefault()
    window.addEventListener("beforeunload", ask)
    return () => window.removeEventListener("beforeunload", ask)
  }, [])
  return (
    <div className="flex max-w-sm flex-col gap-4" role="group" aria-labelledby="recovery-title">
      <div className="flex flex-col gap-1">
        <h3 id="recovery-title" tabIndex={-1} ref={title} className="text-sm font-semibold outline-none">
          Guarde os códigos de recuperação
        </h3>
        <p className="text-sm text-muted-foreground">
          Eles são a sua entrada se você perder o celular. Cada um serve uma vez, e eles só aparecem agora. Guarde fora
          do celular, como num gerenciador de senhas.
        </p>
      </div>
      <ul className="grid grid-cols-1 gap-x-6 gap-y-1.5 rounded-lg border border-border p-3 font-mono text-sm tabular-nums min-[400px]:grid-cols-2">
        {codes.map((code) => (
          <li key={code}>{code}</li>
        ))}
      </ul>
      <div className="flex flex-wrap gap-2">
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="pointer-coarse:h-11"
          onClick={() => void copyText(text, "Códigos de recuperação")}
        >
          <CopyIcon data-icon="inline-start" />
          Copiar
        </Button>
        <Button
          size="sm"
          variant="outline"
          className="pointer-coarse:h-11"
          nativeButton={false}
          render={
            <a
              download="codigos-de-recuperacao.txt"
              href={`data:text/plain;charset=utf-8,${encodeURIComponent(text + "\n")}`}
            />
          }
        >
          <DownloadIcon data-icon="inline-start" />
          Baixar
        </Button>
      </div>
      <Button type="button" size="sm" className="self-start pointer-coarse:h-11" onClick={onDone}>
        {done}
      </Button>
    </div>
  )
}
