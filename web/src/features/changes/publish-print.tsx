import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { EyeIcon, GlobeIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { LoadError } from "@/features/settings/load-error"
import { api, type BrowserPrint, type PrintAudience, type PrintTargets } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

const AUDIENCE: Record<PrintAudience, (server: string) => string> = {
  project: () => "Vê a imagem quem tem acesso ao repositório.",
  internal: (server) => `Vê a imagem quem tem conta no ${server}, mesmo sem acesso ao repositório.`,
  link: () => "Vê a imagem qualquer pessoa que tiver o endereço dela, mesmo sem conta.",
  public: () => "O repositório é público: qualquer pessoa na internet vê a imagem.",
}
const isOpen = (audience: PrintAudience) => audience === "public" || audience === "link"

/** Mostra onde o print vai aparecer e quem poderá vê-lo, antes de publicar. A imagem inteira fica logo abaixo. */
export function PublishPrint({ print, name, onDone }: { print: BrowserPrint; name: string; onDone: () => void }) {
  const targets = useQuery({
    queryKey: queryKeys.printTargets(print.sandboxId),
    queryFn: () => api.getPrintTargets(print.sandboxId),
    // Quem vê o repositório pode ter mudado desde a última vez.
    gcTime: 0,
    staleTime: 0,
  })
  return (
    <section
      aria-label="Publicar este print"
      className="border-b border-border bg-popover px-4 py-4 text-sm"
      aria-busy={targets.isPending}
    >
      {targets.isPending ? (
        <Skeleton className="h-32" />
      ) : targets.isError ? (
        <LoadError what="onde ele pode sair" error={targets.error} onRetry={() => void targets.refetch()} />
      ) : (
        <Choices print={print} name={name} data={targets.data} onDone={onDone} />
      )}
    </section>
  )
}

function Choices({
  print,
  name,
  data,
  onDone,
}: {
  print: BrowserPrint
  name: string
  data: PrintTargets
  onDone: () => void
}) {
  const { change = "MR ou PR", server = "servidor de código", audience } = data
  if (data.unavailable) {
    return <p className="max-w-[65ch] text-pretty">Aqui não dá para publicar: {data.unavailable}.</p>
  }
  const free = data.targets.filter((t) => !print.posts.some((post) => post.url === t.url))
  if (free.length === 0 || !audience) {
    return (
      <p className="max-w-[65ch] text-pretty">
        {data.targets.length > 0
          ? `Este print já está em todos os ${change}s abertos desta sandbox.`
          : `Nenhum ${change} aberto nesta sandbox. Use Abrir ${change}, no alto da sessão, ou peça ao agente.`}
      </p>
    )
  }
  return (
    <PublishForm
      print={print}
      name={name}
      data={{ ...data, change, server, targets: free }}
      audience={audience}
      onDone={onDone}
    />
  )
}

function PublishForm({
  print,
  name,
  data,
  audience,
  onDone,
}: {
  print: BrowserPrint
  name: string
  data: PrintTargets & { change: string; server: string }
  audience: PrintAudience
  onDone: () => void
}) {
  const queryClient = useQueryClient()
  const [chosen, setChosen] = useState(data.targets[0].url)
  const [alt, setAlt] = useState(name)
  const target = data.targets.find((t) => t.url === chosen) ?? data.targets[0]
  const publish = useMutation({
    mutationFn: () => api.publishPrint(print, { number: target.number, alt: alt.trim(), audience }),
    onSuccess: (post) => {
      toast.success(`Print publicado em ${post.ref}`)
      onDone()
    },
    onError: toastError("Não foi possível publicar o print"),
    // Também na recusa: o MR ou quem vê o repositório pode ter mudado.
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.prints(print.sandboxId) }),
        queryClient.invalidateQueries({ queryKey: queryKeys.printTargets(print.sandboxId) }),
      ]),
  })
  const AudienceIcon = isOpen(audience) ? GlobeIcon : EyeIcon
  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        publish.mutate()
      }}
    >
      <Field>
        <FieldLabel htmlFor="print-target">{data.change} que recebe o print</FieldLabel>
        <OptionSelect
          id="print-target"
          autoFocus
          options={data.targets.map((t) => ({ value: t.url, label: `${t.ref} ${t.title}` }))}
          value={target.url}
          onChange={setChosen}
        />
        <FieldDescription>
          Sai como um comentário em <span className="font-mono text-xs break-all">{data.project}</span>, com a conta{" "}
          <span className="font-mono text-xs">{data.account}</span>
          {data.teamAccount ? ", do time, dizendo que foi a seu pedido." : "."}
        </FieldDescription>
      </Field>
      <Field>
        <FieldLabel htmlFor="print-alt">Descrição da imagem</FieldLabel>
        <Input
          id="print-alt"
          maxLength={200}
          value={alt}
          onChange={(e) => setAlt(e.target.value)}
          className="pointer-coarse:h-11"
          aria-describedby="print-alt-help"
        />
        <FieldDescription id="print-alt-help">
          Para quem não vê a imagem. Símbolos como @, # e barras saem do texto.
        </FieldDescription>
      </Field>
      <div className="flex max-w-[65ch] flex-col gap-2">
        <p className="flex items-start gap-2 font-medium text-pretty">
          <AudienceIcon
            aria-hidden
            className={isOpen(audience) ? "mt-0.5 size-4 shrink-0 text-warning" : "mt-0.5 size-4 shrink-0"}
          />
          {AUDIENCE[audience](data.server)}
        </p>
        <p className="text-pretty text-muted-foreground">
          Confira a imagem inteira, abaixo: senha, token e dados de alguém saem junto. Apagar o print aqui depois não o
          tira do {data.server}.
        </p>
      </div>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={publish.isPending}>
          {publish.isPending ? "Publicando…" : `Publicar em ${target.ref}`}
        </Button>
        <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onDone}>
          Cancelar
        </Button>
      </div>
    </form>
  )
}
