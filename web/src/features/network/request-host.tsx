import { useId, useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { api } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"

const MIN_REASON = 10

/**
 * Pede a quem administra um destino para um blueprint. Não é um <form>: ele também aparece
 * dentro do formulário da rede do blueprint.
 */
export function RequestHost({
  blueprintId,
  blueprint,
  host,
  onClose,
}: {
  blueprintId: string
  blueprint: string
  host: string
  onClose: () => void
}) {
  const id = useId()
  const queryClient = useQueryClient()
  const [reason, setReason] = useState("")
  const ask = useMutation({
    mutationFn: () => api.requestNetworkHost({ blueprintId, host, reason: reason.trim() }),
    onSuccess: async (request) => {
      toast.success(request.mine ? "Pedido enviado" : "Este destino já foi pedido", {
        description: "Quem administra decide. A resposta aparece aqui e nas suas notificações.",
      })
      onClose()
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.network }),
        queryClient.invalidateQueries({ queryKey: queryKeys.blueprintNetwork(blueprintId) }),
        queryClient.invalidateQueries({ queryKey: queryKeys.sandboxNetworks }),
      ])
    },
  })
  return (
    <div
      role="group"
      aria-label={`Pedir acesso a ${host}`}
      className="flex w-full max-w-md flex-col gap-3 py-2"
      onKeyDown={(e) => {
        if (e.key !== "Escape") return
        e.stopPropagation() // fecha só o pedido, e não o diálogo em volta
        onClose()
      }}
    >
      <Field data-invalid={ask.isError}>
        <FieldLabel htmlFor={`${id}-reason`}>Para que serve</FieldLabel>
        <Textarea
          id={`${id}-reason`}
          autoFocus
          rows={2}
          maxLength={500}
          placeholder="Baixar as bibliotecas internas do projeto."
          aria-describedby={`${id}-help`}
          value={reason}
          onChange={(e) => setReason(e.target.value)}
        />
        <FieldDescription id={`${id}-help`}>
          De {MIN_REASON} a 500 caracteres. Vale só para o blueprint {blueprint}
          {host.startsWith(".") && ", em todos os subdomínios"}. Quem administra decide.
        </FieldDescription>
        {ask.isError && <FieldError>{ask.error.message}</FieldError>}
      </Field>
      <div className="flex flex-wrap gap-2">
        <Button
          size="sm"
          className="pointer-coarse:h-11"
          disabled={reason.trim().length < MIN_REASON || ask.isPending}
          onClick={() => ask.mutate()}
        >
          {ask.isPending && <Spinner data-icon="inline-start" />}
          Enviar pedido
        </Button>
        <Button variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onClose}>
          Cancelar
        </Button>
      </div>
    </div>
  )
}
