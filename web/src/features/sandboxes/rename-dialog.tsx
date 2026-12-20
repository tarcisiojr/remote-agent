import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Field, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { api } from "@/lib/api"
import type { SandboxView } from "../sessions/model"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

interface RenameDialogProps {
  sandbox: Pick<SandboxView, "id" | "title">
  open: boolean
  onOpenChange: (open: boolean) => void
}

/** Muda o título com que a sandbox aparece nas listas. */
export function RenameDialog({ sandbox, open, onOpenChange }: RenameDialogProps) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        {/* Montado a cada abertura: começa sempre com o título atual. */}
        <RenameForm sandbox={sandbox} onDone={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  )
}

function RenameForm({ sandbox, onDone }: { sandbox: RenameDialogProps["sandbox"]; onDone: () => void }) {
  const [title, setTitle] = useState(sandbox.title)
  const queryClient = useQueryClient()
  const save = useMutation({
    mutationFn: () => api.renameSandbox(sandbox.id, title.trim()),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes })
      onDone()
    },
    onError: toastError("Não foi possível renomear"),
  })
  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (!save.isPending) save.mutate()
      }}
    >
      <DialogHeader>
        <DialogTitle>Renomear a sandbox</DialogTitle>
        <DialogDescription>
          O agente não troca o título que você escolher. Em branco, ele volta a escolher sozinho.
        </DialogDescription>
      </DialogHeader>
      <Field>
        <FieldLabel htmlFor="sandbox-title">Do que se trata</FieldLabel>
        <Input id="sandbox-title" maxLength={80} value={title} onChange={(e) => setTitle(e.target.value)} />
      </Field>
      <DialogFooter>
        <DialogClose render={<Button type="button" variant="outline" />}>Cancelar</DialogClose>
        <Button type="submit" disabled={save.isPending}>
          {save.isPending && <Spinner data-icon="inline-start" />}
          Salvar
        </Button>
      </DialogFooter>
    </form>
  )
}
