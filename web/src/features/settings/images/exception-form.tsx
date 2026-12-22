import { useId, useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { api, type ImageExceptionRequest } from "@/lib/api"
import { day } from "@/lib/image-check"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

const MIN_REASON = 10
const MAX_DAYS = 90
const DAY_MS = 86_400_000

/** Aceita uma falha, ou uma imagem não verificada, com motivo e prazo. */
export function ExceptionForm({
  blueprintId,
  finding,
  onClose,
}: {
  blueprintId: string
  /** A falha aceita; ausente, aceita que a imagem não foi verificada. */
  finding?: { id: string; package: string }
  /** accepted diz que ela foi registrada, e não cancelada. */
  onClose: (accepted: boolean) => void
}) {
  const id = useId()
  const queryClient = useQueryClient()
  const [reason, setReason] = useState("")
  const [days, setDays] = useState("30")
  const [scope, setScope] = useState<ImageExceptionRequest["scope"]>("blueprint")
  const [today] = useState(() => Date.now())
  const count = Number(days)
  const valid = reason.trim().length >= MIN_REASON && Number.isInteger(count) && count >= 1 && count <= MAX_DAYS
  const create = useMutation({
    mutationFn: () =>
      api.createImageException({
        scope,
        targetId: scope === "blueprint" ? blueprintId : undefined,
        kind: finding ? "vulnerability" : "unverified",
        vulnId: finding?.id,
        package: finding?.package,
        reason: reason.trim(),
        days: count,
      }),
    onSuccess: async (e) => {
      toast.success(`Exceção registrada até ${day(e.expiresAt)}`)
      onClose(true)
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.blueprints }),
        queryClient.invalidateQueries({ queryKey: queryKeys.images }),
      ])
    },
    onError: toastError("Não foi possível registrar a exceção"),
  })
  return (
    <form
      aria-label={finding ? `Exceção para ${finding.id} em ${finding.package}` : "Exceção para a imagem não verificada"}
      className="w-full max-w-md py-2"
      onSubmit={(e) => {
        e.preventDefault()
        if (valid) create.mutate()
      }}
      onKeyDown={(e) => {
        // O menu aberto fecha primeiro.
        if (e.key === "Escape" && !e.defaultPrevented) onClose(false)
      }}
    >
      <FieldGroup className="gap-4">
        <Field>
          <FieldLabel htmlFor={`${id}-reason`}>Por que aceitar</FieldLabel>
          <Textarea
            id={`${id}-reason`}
            autoFocus
            maxLength={500}
            placeholder="O código com a falha não é usado neste projeto."
            value={reason}
            onChange={(e) => setReason(e.target.value)}
          />
          <FieldDescription>De {MIN_REASON} a 500 caracteres. Fica na auditoria.</FieldDescription>
        </Field>
        {finding && (
          <Field>
            <FieldLabel htmlFor={`${id}-scope`}>Onde vale</FieldLabel>
            <OptionSelect
              id={`${id}-scope`}
              options={[
                { value: "blueprint", label: "Só neste blueprint" },
                { value: "organization", label: "Em todas as imagens" },
              ]}
              value={scope}
              onChange={(v) => setScope(v as typeof scope)}
            />
          </Field>
        )}
        <Field>
          <FieldLabel htmlFor={`${id}-days`}>Por quantos dias</FieldLabel>
          <Input
            id={`${id}-days`}
            type="number"
            inputMode="numeric"
            min={1}
            max={MAX_DAYS}
            className="w-24 pointer-coarse:h-11"
            value={days}
            onChange={(e) => setDays(e.target.value)}
          />
          <FieldDescription>
            {count >= 1 && count <= MAX_DAYS
              ? `Vence em ${day(new Date(today + count * DAY_MS).toISOString())}.`
              : `De 1 a ${MAX_DAYS}.`}
          </FieldDescription>
        </Field>
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!valid || create.isPending}>
            {create.isPending && <Spinner data-icon="inline-start" />}
            Registrar exceção
          </Button>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => onClose(false)}
          >
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}
