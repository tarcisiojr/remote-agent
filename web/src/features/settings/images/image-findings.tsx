import { useEffect, useRef, useState } from "react"
import { flushSync } from "react-dom"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { OctagonXIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { useMe } from "@/features/auth/auth-gate"
import { api, type ImageCheck, type ImageFinding } from "@/lib/api"
import { day, findingLink, severityName } from "@/lib/image-check"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { LoadError } from "../load-error"
import { ExceptionForm } from "./exception-form"

const GROUPS: { id: ImageFinding["group"]; title: string; help: string }[] = [
  { id: "own", title: "Desta versão", help: "Vieram do Dockerfile. Construir de novo costuma trazer as correções." },
  { id: "excepted", title: "Com exceção", help: "Aceitas por quem administra, por um prazo." },
  {
    id: "base",
    title: "Da imagem base",
    help: "Já vêm na imagem da plataforma, e atualizá-la é o que as corrige. Não impedem.",
  },
]
/** Uma imagem comum tem centenas de falhas baixas: a lista começa pelas piores. */
const FIRST = 10

/** As falhas da imagem de uma versão, no lugar, abaixo dela. */
export function ImageFindings({
  id,
  blueprintId,
  version,
  check,
  canScan,
}: {
  id: string
  blueprintId: string
  version: number
  check: ImageCheck
  canScan: boolean
}) {
  const queryClient = useQueryClient()
  const excepts = allows(useMe(), "images:exceptions")
  const heading = useRef<HTMLHeadingElement>(null)
  useEffect(() => heading.current?.focus(), [])
  const [accepting, setAccepting] = useState(false)
  const findings = useQuery({
    queryKey: queryKeys.imageFindings(blueprintId, version),
    queryFn: () => api.listImageFindings(blueprintId, version),
  })
  const scan = useMutation({
    mutationFn: () => api.scanBlueprint(blueprintId, version),
    onSuccess: () => {
      toast.success("Verificação pedida", { description: "O resultado aparece aqui quando ela terminar." })
      return queryClient.invalidateQueries({ queryKey: queryKeys.blueprints })
    },
    onError: toastError("Não foi possível pedir a verificação"),
  })
  const closeForm = () => {
    setAccepting(false)
    heading.current?.focus()
  }
  const unverified = check.status !== "scanned"
  return (
    <section id={id} aria-label={`Verificação da versão ${version}`} className="flex w-full flex-col gap-4 pt-1 pb-3">
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
        <h4 ref={heading} tabIndex={-1} className="text-sm font-medium outline-none">
          {version ? `Verificação da versão ${version}` : "Verificação da imagem em vigor"}
        </h4>
        <div className="flex flex-wrap gap-2">
          {unverified && excepts && !check.platform && !accepting && (
            <Button variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={() => setAccepting(true)}>
              Aceitar sem verificação
            </Button>
          )}
          {canScan && (
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={scan.isPending}
              onClick={() => scan.mutate()}
            >
              {scan.isPending && <Spinner data-icon="inline-start" />}
              Verificar de novo
            </Button>
          )}
        </div>
      </div>
      {accepting && <ExceptionForm blueprintId={blueprintId} onClose={closeForm} />}
      {findings.isPending && <Skeleton className="h-24 w-full" />}
      {findings.isError && (
        <LoadError what="as falhas" error={findings.error} onRetry={() => void findings.refetch()} />
      )}
      {findings.data?.length === 0 && (
        <p className="text-sm text-muted-foreground">
          {unverified
            ? "Sem um resultado, não dá para dizer que falhas ela tem."
            : "O verificador não achou nenhuma falha conhecida. Ele acredita no que a imagem declara."}
        </p>
      )}
      {GROUPS.map((group) => {
        const items = findings.data?.filter((f) => f.group === group.id) ?? []
        return (
          items.length > 0 && (
            <FindingGroup
              key={group.id}
              title={group.title}
              help={group.help}
              items={items}
              blueprintId={excepts && group.id === "own" ? blueprintId : undefined}
              onAccepted={() => heading.current?.focus()}
            />
          )
        )
      })}
      {check.digest && (
        <p className="text-xs text-muted-foreground">
          Conteúdo <span className="font-mono break-all">{check.digest}</span>
          {check.signatureNote && `. Sem assinatura conferida: ${check.signatureNote}.`}
          {check.signedAt &&
            `, assinado por esta instalação em ${day(check.signedAt)}${check.adopted ? ", ao atualizar a plataforma" : ""}`}
        </p>
      )}
    </section>
  )
}

function FindingGroup({
  title,
  help,
  items,
  blueprintId,
  onAccepted,
}: {
  title: string
  help: string
  items: ImageFinding[]
  /** Presente para quem pode aceitar uma falha. */
  blueprintId?: string
  /** A falha aceita muda de grupo, e o foco não pode ir com ela. */
  onAccepted: () => void
}) {
  const [all, setAll] = useState(false)
  const shown = all ? items : items.slice(0, FIRST)
  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-col gap-0.5">
        <h5 className="text-xs font-medium">
          {title} ({items.length})
        </h5>
        <p className="max-w-[65ch] text-xs text-muted-foreground">{help}</p>
      </div>
      <ul className="flex flex-col divide-y divide-border border-y border-border">
        {shown.map((f) => (
          <Finding key={f.key} finding={f} blueprintId={blueprintId} onAccepted={onAccepted} />
        ))}
      </ul>
      {items.length > shown.length && (
        <Button
          variant="ghost"
          size="sm"
          className="self-start pointer-coarse:h-11"
          aria-label={`Mostrar as ${items.length} falhas: ${title}`}
          onClick={() => setAll(true)}
        >
          Mostrar as {items.length}
        </Button>
      )}
    </div>
  )
}

function Finding({
  finding: f,
  blueprintId,
  onAccepted,
}: {
  finding: ImageFinding
  blueprintId?: string
  onAccepted: () => void
}) {
  const [accepting, setAccepting] = useState(false)
  const button = useRef<HTMLButtonElement>(null)
  const link = findingLink(f)
  const close = (accepted: boolean) => {
    flushSync(() => setAccepting(false)) // o botão volta já, para receber o foco
    if (accepted) {
      onAccepted()
      return
    }
    button.current?.focus()
  }
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-sm">
      <span className="w-18 shrink-0 text-xs">{severityName(f.severity)}</span>
      <div className="flex min-w-0 flex-1 basis-56 flex-col">
        <span className="font-mono text-xs break-all">
          {f.package} {f.version}
        </span>
        <span className="text-xs text-muted-foreground">
          {link ? (
            <a
              href={link}
              target="_blank"
              rel="noreferrer"
              className="inline-block font-mono underline underline-offset-2 pointer-coarse:py-1"
            >
              {f.id}
            </a>
          ) : (
            <span className="font-mono">{f.id}</span>
          )}
          {f.fixed ? (
            <>
              , corrigida em <span className="font-mono break-all">{f.fixed}</span>
            </>
          ) : (
            ", sem correção ainda"
          )}
        </span>
      </div>
      {(f.blocking || f.blocksAt || (blueprintId && !accepting)) && (
        // No celular a linha quebra: as ações ficam sob o pacote, e não sob a gravidade.
        <div className="flex items-center gap-3 max-md:w-full max-md:pl-21">
          {f.blocking && (
            <span className="flex shrink-0 items-center gap-1 text-xs text-destructive">
              <OctagonXIcon aria-hidden className="size-3.5" />
              Impede
            </span>
          )}
          {f.blocksAt && !f.blocking && (
            <span className="text-xs text-muted-foreground">Impede a partir de {day(f.blocksAt)}</span>
          )}
          {blueprintId && !accepting && (
            <Button
              ref={button}
              variant="ghost"
              size="sm"
              className="max-md:first:-ml-2.5 pointer-coarse:h-11"
              aria-label={`Aceitar ${f.id} em ${f.package}`}
              onClick={() => setAccepting(true)}
            >
              Aceitar
            </Button>
          )}
        </div>
      )}
      {blueprintId && accepting && <ExceptionForm blueprintId={blueprintId} finding={f} onClose={close} />}
    </li>
  )
}
