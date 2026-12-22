import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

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
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { TeamField } from "@/features/teams/team-field"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

/**
 * Transforma o workspace da sandbox (repositório clonado, dependências
 * instaladas) num blueprint, para as próximas já nascerem prontas.
 */
export function SaveBlueprintDialog({
  sandboxId,
  open,
  onOpenChange,
}: {
  sandboxId: string
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const [name, setName] = useState("")
  const [description, setDescription] = useState("")
  const [teamId, setTeamId] = useState("")
  const queryClient = useQueryClient()

  const save = useMutation({
    mutationFn: () =>
      api.saveBlueprint(sandboxId, {
        name: name.trim(),
        description: description.trim(),
        teamId: teamId || undefined,
      }),
    onSuccess: async (bp) => {
      onOpenChange(false)
      setName("")
      setDescription("")
      toast.success(`Blueprint "${bp.name}" salvo`, { description: "Já pode ser escolhido em Nova sandbox." })
      await queryClient.invalidateQueries({ queryKey: queryKeys.blueprints })
    },
    onError: (err) => {
      if (!open) toast.error("Não foi possível salvar o blueprint", { description: err.message })
    },
  })

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!save.isPending) save.reset()
        onOpenChange(next)
      }}
    >
      <DialogContent>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (name.trim() && !save.isPending) save.mutate()
          }}
        >
          <DialogHeader>
            <DialogTitle>Salvar como blueprint</DialogTitle>
            <DialogDescription>
              Copia o workspace de <span className="font-mono">{sandboxId}</span> como está agora. O blueprint fica
              disponível para {teamId ? "o time escolhido" : "toda a organização"}; seu login e suas variáveis não
              entram na cópia.
            </DialogDescription>
          </DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="blueprint-name">Nome</FieldLabel>
              <Input
                id="blueprint-name"
                maxLength={60}
                placeholder="API de pagamentos"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="blueprint-description">Descrição (opcional)</FieldLabel>
              <Textarea
                id="blueprint-description"
                rows={2}
                maxLength={300}
                placeholder="Repositório clonado e dependências instaladas"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </Field>
            <TeamField
              id="blueprint-team"
              personal="Toda a organização"
              help="Só quem está no time vê e usa este blueprint."
              value={teamId}
              onChange={setTeamId}
            />
            {save.isError && <FieldError>{save.error.message}</FieldError>}
          </FieldGroup>
          <DialogFooter>
            <DialogClose render={<Button type="button" variant="outline" />}>Cancelar</DialogClose>
            <Button type="submit" disabled={!name.trim() || save.isPending}>
              {save.isPending && <Spinner data-icon="inline-start" />}
              {save.isPending ? "Copiando…" : "Salvar blueprint"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
