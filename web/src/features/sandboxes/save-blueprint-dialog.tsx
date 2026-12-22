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
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { useMe } from "@/features/auth/auth-gate"
import { TeamField } from "@/features/teams/team-field"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

/**
 * Transforma o workspace da sandbox (repositório clonado, dependências
 * instaladas) num blueprint, para as próximas já nascerem prontas.
 */
export function SaveBlueprintDialog({
  sandboxId,
  originTeam,
  accountTeam,
  open,
  onOpenChange,
}: {
  sandboxId: string
  /** De que time veio o workspace: a cópia fica nele ou, fora dele, só com a pessoa. */
  originTeam?: string
  /** Time cuja conta de código leu o workspace: fora dele, não há cópia. */
  accountTeam?: string
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const [name, setName] = useState("")
  const [description, setDescription] = useState("")
  const [teamId, setTeamId] = useState("")
  const queryClient = useQueryClient()
  const me = useMe()
  const origin = me.teams.find((t) => t.id === originTeam)
  const locked = !!accountTeam && !me.teams.some((t) => t.id === accountTeam)
  const audience = originTeam
    ? origin
      ? "o time de origem"
      : "você"
    : teamId
      ? "o time escolhido"
      : "toda a organização"

  const save = useMutation({
    mutationFn: () =>
      api.saveBlueprint(sandboxId, {
        name: name.trim(),
        description: description.trim(),
        teamId: originTeam ? origin?.id : teamId || undefined,
      }),
    onSuccess: async (bp) => {
      onOpenChange(false)
      setName("")
      setDescription("")
      toast.success(`Blueprint "${bp.name}" salvo`, {
        description: bp.teamId
          ? "Seu time já pode escolhê-lo em Nova sandbox."
          : bp.private
            ? "Só você pode escolhê-lo em Nova sandbox."
            : "Já pode ser escolhido em Nova sandbox.",
      })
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
            if (name.trim() && !locked && !save.isPending) save.mutate()
          }}
        >
          <DialogHeader>
            <DialogTitle>Salvar como blueprint</DialogTitle>
            <DialogDescription>
              Copia o workspace de <span className="font-mono">{sandboxId}</span> como está agora.
              {!locked && ` O blueprint fica disponível para ${audience}.`} Seu login e suas variáveis não entram na
              cópia.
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
            {locked ? (
              <FieldError>
                O conteúdo desta sandbox foi lido com a conta de código de um time de que você não faz parte, ou de mais
                de um. Ele não pode virar blueprint.
              </FieldError>
            ) : originTeam ? (
              <FieldDescription>
                {origin
                  ? accountTeam
                    ? `O conteúdo foi lido com a conta de código do time ${origin.name}: a cópia fica nele, e só quem é do time a usa.`
                    : `O workspace veio de um blueprint do time ${origin.name}, e a cópia fica nele.`
                  : "O workspace veio de um time de que você não faz parte, ou de mais de um. A cópia fica só com você."}
              </FieldDescription>
            ) : (
              <TeamField
                id="blueprint-team"
                personal="Toda a organização"
                help="Só quem está no time vê e usa este blueprint."
                risk="Os maintainers podem editá-lo, e o que ele executa roda nas sandboxes de quem o usa."
                value={teamId}
                onChange={setTeamId}
              />
            )}
            {save.isError && <FieldError>{save.error.message}</FieldError>}
          </FieldGroup>
          <DialogFooter>
            <DialogClose render={<Button type="button" variant="outline" />}>Cancelar</DialogClose>
            <Button type="submit" disabled={!name.trim() || locked || save.isPending}>
              {save.isPending && <Spinner data-icon="inline-start" />}
              {save.isPending ? "Copiando…" : "Salvar blueprint"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
