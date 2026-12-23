import { useMutation, useQueryClient } from "@tanstack/react-query"
import { ArrowLeftIcon, DownloadIcon, ExternalLinkIcon, SendIcon } from "lucide-react"
import { useRef, useState } from "react"

import { Button, buttonVariants } from "@/components/ui/button"
import { SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { ConfirmDeleteButton } from "@/features/settings/confirm-delete-button"
import { api, type BrowserPrint } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { formatRelative } from "@/lib/session-status"
import { toastError } from "@/lib/toast-error"
import { cn } from "@/lib/utils"
import { PublishPrint } from "./publish-print"

/** O título e o endereço vêm da página aberta pelo agente: aparecem como texto, nunca como link. */
const nameOf = (print: BrowserPrint) => print.title || print.url || "Página sem título"

/** Os prints que o agente tirou, do mais novo ao mais antigo. */
export function PrintList({
  prints,
  now,
  onOpen,
}: {
  prints: BrowserPrint[]
  now: Date
  onOpen: (print: BrowserPrint) => void
}) {
  if (prints.length === 0) {
    return <p className="text-sm text-muted-foreground">Nenhum print guardado.</p>
  }
  return (
    <ul className="grid gap-x-4 gap-y-5 sm:grid-cols-2">
      {prints.map((print) => (
        <li key={print.id}>
          <button
            type="button"
            onClick={() => onOpen(print)}
            className="group flex w-full flex-col gap-2 rounded-md text-left focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
          >
            <img
              src={api.printThumbUrl(print)}
              alt=""
              loading="lazy"
              width={480}
              height={270}
              className="aspect-video w-full rounded-md border border-border bg-muted object-cover object-top transition-colors duration-150 group-hover:border-ring"
            />
            <span className="flex w-full min-w-0 flex-col gap-0.5">
              <span className="flex items-baseline justify-between gap-3">
                <span className="truncate text-sm">{nameOf(print)}</span>
                <PrintTime print={print} now={now} />
              </span>
              <span className="truncate font-mono text-xs text-muted-foreground">{print.url}</span>
              {print.session && <span className="truncate text-xs text-muted-foreground">Sessão {print.session}</span>}
              {print.posts.length > 0 && (
                <span className="flex min-w-0 items-center gap-1 text-xs text-muted-foreground">
                  <SendIcon aria-hidden className="size-3 shrink-0" />
                  <span className="truncate">Publicado em {print.posts.map((post) => post.ref).join(", ")}</span>
                </span>
              )}
            </span>
          </button>
        </li>
      ))}
    </ul>
  )
}

function PrintTime({ print, now }: { print: BrowserPrint; now: Date }) {
  return (
    <time
      dateTime={print.createdAt}
      title={new Date(print.createdAt).toLocaleString("pt-BR")}
      className="shrink-0 text-xs text-muted-foreground tabular-nums"
    >
      {formatRelative(new Date(print.createdAt), now)}
    </time>
  )
}

/** Um print inteiro, para ver, publicar, baixar ou apagar. */
export function PrintView({ print, now, onBack }: { print: BrowserPrint; now: Date; onBack: () => void }) {
  const queryClient = useQueryClient()
  const [publishing, setPublishing] = useState(false)
  const publishButton = useRef<HTMLButtonElement>(null)
  const closePublish = () => {
    setPublishing(false)
    // O botão que tinha o foco saiu da tela com o formulário.
    publishButton.current?.focus()
  }
  const remove = useMutation({
    mutationFn: () => api.deletePrint(print),
    onSuccess: onBack,
    onError: toastError("Não foi possível apagar o print"),
    // Também na recusa: ele pode já ter sumido pelo prazo.
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.prints(print.sandboxId) }),
  })
  const url = api.printUrl(print)
  return (
    <>
      <SheetHeader className="flex-row items-center gap-2 pr-12">
        <Button
          variant="ghost"
          size="icon-sm"
          aria-label="Voltar aos prints"
          // O botão que abriu o print saiu da tela com a lista.
          autoFocus
          className="pointer-coarse:size-11"
          onClick={onBack}
        >
          <ArrowLeftIcon />
        </Button>
        <div className="flex min-w-0 flex-col gap-0.5">
          <SheetTitle className="truncate text-sm" title={nameOf(print)}>
            {nameOf(print)}
          </SheetTitle>
          <SheetDescription className="truncate font-mono text-xs" title={print.url}>
            {print.url}
          </SheetDescription>
        </div>
      </SheetHeader>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 pb-3 text-xs text-muted-foreground">
        <PrintTime print={print} now={now} />
        <span className="font-mono tabular-nums">
          {print.width} × {print.height}
        </span>
        <span className="ml-auto flex items-center gap-1">
          <Button
            ref={publishButton}
            variant="ghost"
            size="sm"
            className="text-foreground pointer-coarse:h-11"
            aria-expanded={publishing}
            onClick={() => setPublishing(!publishing)}
          >
            <SendIcon data-icon="inline-start" />
            Publicar
          </Button>
          <a
            href={url}
            download={`print-${print.id}.${print.mediaType.replace("image/", "")}`}
            className={cn(buttonVariants({ variant: "ghost", size: "sm" }), "text-foreground pointer-coarse:h-11")}
          >
            <DownloadIcon data-icon="inline-start" />
            Baixar
          </a>
          <ConfirmDeleteButton
            label="Apagar print"
            title="Apagar este print?"
            description={
              print.posts.length > 0
                ? `Ele some da plataforma, mas continua no servidor de código, em ${print.posts.map((post) => post.ref).join(", ")}. Lá, só quem administra o projeto o apaga.`
                : "Ele some da plataforma. Uma cópia que você baixou ou anexou continua onde está."
            }
            confirmLabel="Apagar"
            disabled={remove.isPending}
            onConfirm={() => remove.mutate()}
          />
        </span>
      </div>
      {print.posts.length > 0 && (
        <ul
          aria-label="Onde ele foi publicado"
          className="flex flex-wrap gap-x-4 px-4 pb-3 text-xs text-muted-foreground"
        >
          {print.posts.map((post) => (
            <li key={post.url + post.createdAt}>
              <a
                href={post.url}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1 underline-offset-2 hover:underline pointer-coarse:min-h-11"
              >
                Publicado em {post.ref}
                {post.byAgent && " pelo agente"}, {formatRelative(new Date(post.createdAt), now)}
                <ExternalLinkIcon aria-hidden className="size-3 shrink-0" />
              </a>
            </li>
          ))}
        </ul>
      )}
      <div className="min-h-0 flex-1 overflow-auto overscroll-contain border-t border-border bg-muted">
        {publishing && <PublishPrint print={print} name={nameOf(print)} onDone={closePublish} />}
        <div className="p-4">
          <img
            src={url}
            alt={`Print de ${nameOf(print)}`}
            width={print.width}
            height={print.height}
            className="h-auto w-full rounded-md border border-border"
          />
        </div>
      </div>
    </>
  )
}
