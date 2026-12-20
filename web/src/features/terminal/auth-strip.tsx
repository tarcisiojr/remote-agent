import { CopyIcon, ExternalLinkIcon, KeyRoundIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"

/**
 * Página de login que o agente pediu para abrir. Mostra o endereço do site: o
 * link vem da sandbox, e a pessoa precisa saber para onde vai.
 */
export function AuthStrip({ url }: { url: string }) {
  const copy = () =>
    navigator.clipboard.writeText(url).then(
      () => toast.success("Link copiado"),
      () => toast.error("O navegador não deixou copiar o link")
    )
  return (
    <div role="status" className="flex items-center gap-2 border-b border-border px-3 py-1.5 text-sm">
      <KeyRoundIcon aria-hidden className="size-4 shrink-0 text-primary" />
      <span className="min-w-0 flex-1">
        O agente pede login em <strong className="font-medium break-all">{new URL(url).host}</strong>
      </span>
      <Button
        variant="ghost"
        size="icon-sm"
        className="pointer-coarse:size-11"
        aria-label="Copiar o link de login"
        onClick={() => void copy()}
      >
        <CopyIcon />
      </Button>
      <Button
        size="sm"
        className="pointer-coarse:h-11"
        nativeButton={false}
        render={<a href={url} target="_blank" rel="noreferrer noopener" />}
      >
        <ExternalLinkIcon data-icon="inline-start" />
        Abrir
      </Button>
    </div>
  )
}
