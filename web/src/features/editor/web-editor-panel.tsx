import { useEffect, useRef } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { ExternalLinkIcon } from "lucide-react"

import { Button, buttonVariants } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { api, type SandboxWebEditor, type WebEditorMissing } from "@/lib/api"
import { formatDuration, formatUntil } from "@/lib/duration"
import { formatMemory } from "@/lib/lifecycle"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { cn } from "@/lib/utils"

const MISSING: Record<WebEditorMissing, string> = {
  domain: "o domínio de preview",
  image: "a imagem do editor",
}

/** Abre, acompanha e encerra o editor no navegador de uma sandbox. */
export function WebEditorPanel({
  sandboxId,
  data,
  on,
}: {
  sandboxId: string
  data: SandboxWebEditor
  /** A sandbox está ligada: só assim dá para iniciar um. */
  on: boolean
}) {
  const queryClient = useQueryClient()
  const onSettled = () => queryClient.invalidateQueries({ queryKey: queryKeys.webEditor(sandboxId) })
  const open = useMutation({
    mutationFn: () => api.openWebEditor(sandboxId),
    onSettled,
    onError: toastError("Não foi possível abrir o editor"),
  })
  const end = useMutation({
    mutationFn: () => api.endWebEditor(sandboxId),
    onSettled,
    onError: toastError("Não foi possível encerrar o editor"),
  })
  const { editor, allowed, missing } = data
  const live = editor && editor.status !== "ended"
  const ready = editor?.status === "ready"
  const link = useRef<HTMLAnchorElement>(null)
  const stop = useRef<HTMLButtonElement>(null)
  // Quem esperava com o foco em Cancelar não pode encerrar o editor sem querer.
  useEffect(() => {
    if (ready && document.activeElement === stop.current) link.current?.focus()
  }, [ready])
  if (missing && !live) {
    return (
      <p className="text-sm text-pretty">
        Esta instalação ainda não oferece o editor no navegador: falta {MISSING[missing]}. Peça a quem a administra.
      </p>
    )
  }
  return (
    <>
      <p role="status" className="text-sm text-pretty">
        {ready && editor.expiresAt
          ? `Pronto. Ele se encerra ${formatUntil(new Date(editor.expiresAt), new Date())}, ou depois de ${formatDuration(data.idleSeconds)} sem uso.`
          : live
            ? "Iniciando. Costuma levar menos de um minuto."
            : editor?.reason
              ? `O editor foi encerrado: ${editor.reason}. O que você salvou continua no workspace.`
              : `Fica aberto por até ${formatDuration(data.seconds.value)}, ocupa ${formatMemory(data.memoryMb.value)} de memória e se encerra depois de ${formatDuration(data.idleSeconds)} sem uso.`}
      </p>
      <div className="flex flex-wrap gap-2">
        {ready && (
          <a
            ref={link}
            href={editor.url}
            target="_blank"
            rel="noopener"
            className={cn(buttonVariants({ size: "sm" }), "pointer-coarse:h-11")}
          >
            <ExternalLinkIcon data-icon="inline-start" />
            Abrir em outra aba
          </a>
        )}
        {live ? (
          <Button
            ref={stop}
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={end.isPending}
            onClick={() => end.mutate()}
          >
            {/* O texto acima já diz o estado a quem não vê o ícone. */}
            {(end.isPending || !ready) && <Spinner aria-hidden data-icon="inline-start" />}
            {ready ? "Encerrar o editor" : "Cancelar"}
          </Button>
        ) : (
          allowed.value &&
          on && (
            <Button size="sm" className="pointer-coarse:h-11" disabled={open.isPending} onClick={() => open.mutate()}>
              {open.isPending && <Spinner aria-hidden data-icon="inline-start" />}
              {editor ? "Iniciar outro editor" : "Iniciar o editor"}
            </Button>
          )
        )}
      </div>
    </>
  )
}
