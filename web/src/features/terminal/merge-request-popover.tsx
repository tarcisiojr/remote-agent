import { useState } from "react"
import { useMutation } from "@tanstack/react-query"
import { GitPullRequestIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { useConnections } from "@/features/connections/use-connections"
import { usePanel, type PanelProps } from "@/features/header/use-panel"
import { api } from "@/lib/api"
import { repoProvider, SCM } from "@/lib/scm"
import { toastError } from "@/lib/toast-error"

/**
 * Abre um merge request ou pull request (sempre draft) a partir do branch que o
 * agente enviou. Usa o token do próprio usuário no servidor do repositório.
 */
export function MergeRequestPopover({
  ref,
  menu,
  sandboxId,
  repoUrl,
  defaultTarget,
}: PanelProps & {
  sandboxId: string
  repoUrl: string
  defaultTarget?: string
}) {
  const terms = SCM[repoProvider(repoUrl, useConnections().data)]
  const [open, setOpen] = usePanel(ref)
  const [source, setSource] = useState("")
  const [target, setTarget] = useState(defaultTarget || "main")
  const [title, setTitle] = useState("")
  const [description, setDescription] = useState("")

  const create = useMutation({
    mutationFn: () =>
      api.createMergeRequest(sandboxId, {
        sourceBranch: source.trim(),
        targetBranch: target.trim(),
        title: title.trim(),
        description,
      }),
    onSuccess: (mr) => {
      setOpen(false)
      toast.success(`${terms.short} ${terms.mark}${mr.iid} aberto como draft`, {
        action: { label: "Abrir", onClick: () => window.open(mr.webUrl, "_blank", "noopener") },
      })
    },
    onError: toastError(`Não foi possível abrir o ${terms.short}`),
  })
  const ready = source.trim() && target.trim() && title.trim()

  return (
    <Popover open={open} onOpenChange={setOpen}>
      {!menu && (
        <PopoverTrigger
          render={
            <Button
              variant="ghost"
              size="sm"
              title={`Abrir ${terms.short}`}
              className="pointer-coarse:h-11 pointer-coarse:min-w-11"
            >
              <GitPullRequestIcon data-icon="inline-start" />
              <span className="sr-only @min-[60rem]/header:not-sr-only">Abrir {terms.short}</span>
            </Button>
          }
        />
      )}
      <PopoverContent
        aria-label={`Abrir ${terms.short}`}
        anchor={menu}
        finalFocus={menu}
        align="end"
        className="w-96 max-w-[calc(100vw-1rem)]"
      >
        <form
          onSubmit={(e) => {
            e.preventDefault()
            if (ready) create.mutate()
          }}
        >
          <FieldGroup>
            <div className="grid grid-cols-2 gap-3">
              <Field>
                <FieldLabel htmlFor="mr-source">Branch de origem</FieldLabel>
                <Input
                  id="mr-source"
                  className="font-mono"
                  placeholder="feature/…"
                  value={source}
                  onChange={(e) => setSource(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="mr-target">Destino</FieldLabel>
                <Input
                  id="mr-target"
                  className="font-mono"
                  value={target}
                  onChange={(e) => setTarget(e.target.value)}
                />
              </Field>
            </div>
            <Field>
              <FieldLabel htmlFor="mr-title">Título</FieldLabel>
              <Input id="mr-title" value={title} onChange={(e) => setTitle(e.target.value)} />
            </Field>
            <Field>
              <FieldLabel htmlFor="mr-description">Descrição</FieldLabel>
              <Textarea
                id="mr-description"
                rows={4}
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
              <FieldDescription>
                O branch precisa ter sido enviado (git push). O {terms.short} abre como draft.
              </FieldDescription>
            </Field>
            <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready || create.isPending}>
              {create.isPending && <Spinner data-icon="inline-start" />}
              Abrir {terms.request}
            </Button>
          </FieldGroup>
        </form>
      </PopoverContent>
    </Popover>
  )
}
