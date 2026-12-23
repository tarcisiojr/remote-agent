import { useId, useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { api } from "@/lib/api"
import { typedHost } from "@/lib/network-hosts"
import { queryKeys } from "@/lib/query-keys"

const MIN_REASON = 10

/** Para quem se pede: um blueprint ou um time. */
export interface RequestTarget {
  blueprintId?: string
  teamId?: string
  name: string
}

/** "o time Pagamentos" ou "o blueprint API". */
const audience = (t: RequestTarget) => (t.teamId ? `o time ${t.name}` : `o blueprint ${t.name}`)

/**
 * Pede um destino a quem administra. Sem `host`, a pessoa o digita; com mais de um alvo, escolhe
 * para quem. Não é um <form>: ele também aparece dentro do formulário da rede do blueprint.
 */
export function RequestHost({
  targets,
  host: fixed,
  sandboxId,
  onClose,
}: {
  targets: RequestTarget[]
  host?: string
  /** Onde o destino foi recusado: permite pedir o nome completo de um da rede interna. */
  sandboxId?: string
  onClose: () => void
}) {
  const id = useId()
  const queryClient = useQueryClient()
  const [typed, setTyped] = useState("")
  const [reason, setReason] = useState("")
  const [chosen, setChosen] = useState(0)
  const target = targets[chosen] ?? targets[0]
  const host = fixed ?? typedHost(typed)
  const ask = useMutation({
    mutationFn: () => {
      const { blueprintId, teamId } = target
      return api.requestNetworkHost({ blueprintId, teamId, sandboxId, host, reason: reason.trim() })
    },
    onSuccess: async (request) => {
      toast.success(request.mine ? "Pedido enviado" : "Este destino já foi pedido", {
        description: "Quem administra decide. A resposta aparece aqui e nas suas notificações.",
      })
      onClose()
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.network }),
        queryClient.invalidateQueries({ queryKey: queryKeys.blueprintNetworks }),
        queryClient.invalidateQueries({ queryKey: queryKeys.sandboxNetworks }),
      ])
    },
  })
  return (
    <div
      role="group"
      aria-label={fixed ? `Pedir acesso a ${fixed}` : "Pedir um destino"}
      className="flex w-full max-w-md flex-col gap-3 py-2"
      onKeyDown={(e) => {
        if (e.key !== "Escape") return
        e.stopPropagation() // fecha só o pedido, e não o diálogo em volta
        onClose()
      }}
    >
      {fixed === undefined && (
        <Field>
          <FieldLabel htmlFor={`${id}-host`}>Destino</FieldLabel>
          <Input
            id={`${id}-host`}
            autoFocus
            className="font-mono pointer-coarse:h-11"
            placeholder="registry.exemplo.com"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            aria-describedby={`${id}-host-help`}
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
          />
          <FieldDescription id={`${id}-host-help`}>
            Um domínio ou uma URL; <span className="font-mono">*.dominio</span> vale para os subdomínios.
          </FieldDescription>
        </Field>
      )}
      {targets.length > 1 && (
        <fieldset className="flex flex-col">
          <legend className="text-sm font-medium">Para quem</legend>
          {targets.map((t, i) => (
            <label
              key={t.teamId ?? t.blueprintId}
              className="flex min-h-8 cursor-pointer items-center gap-2 self-start text-sm pointer-coarse:min-h-11"
            >
              <input
                type="radio"
                name={`${id}-target`}
                className="size-4 shrink-0 accent-primary outline-offset-2 focus-visible:outline-2 focus-visible:outline-ring dark:scheme-dark"
                checked={i === chosen}
                onChange={() => setChosen(i)}
              />
              <span className="min-w-0 wrap-anywhere">
                {t.teamId ? `As sandboxes do time ${t.name}` : `Quem usa o blueprint ${t.name}`}
              </span>
            </label>
          ))}
        </fieldset>
      )}
      <Field data-invalid={ask.isError}>
        <FieldLabel htmlFor={`${id}-reason`}>Para que serve</FieldLabel>
        <Textarea
          id={`${id}-reason`}
          autoFocus={fixed !== undefined}
          rows={2}
          maxLength={500}
          placeholder="Baixar as bibliotecas internas do projeto."
          aria-describedby={`${id}-help`}
          value={reason}
          onChange={(e) => setReason(e.target.value)}
        />
        <FieldDescription id={`${id}-help`}>
          De {MIN_REASON} a 500 caracteres. Vale só para {audience(target)}
          {host.startsWith(".") && ", em todos os subdomínios"}. Quem administra decide.
        </FieldDescription>
        {ask.isError && <FieldError>{ask.error.message}</FieldError>}
      </Field>
      <div className="flex flex-wrap gap-2">
        <Button
          size="sm"
          className="pointer-coarse:h-11"
          disabled={!host || reason.trim().length < MIN_REASON || ask.isPending}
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
