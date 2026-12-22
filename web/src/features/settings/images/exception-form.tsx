import { useId, useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { OptionSelect, type Option } from "@/components/option-select"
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

/**
 * Aceita uma falha, ou uma imagem não verificada, com motivo e prazo. No blueprint, a falha
 * vem da lista dele; no agente, que não tem uma, a pessoa a copia da recusa.
 */
export function ExceptionForm({
  blueprintId,
  agents = [],
  finding,
  onClose,
}: {
  blueprintId?: string
  /** Sem blueprint, os agentes de que se escolhe um. */
  agents?: readonly Option[]
  /** A falha aceita; ausente, aceita que a imagem não foi verificada. */
  finding?: { id: string; package: string }
  /** accepted diz que ela foi registrada, e não cancelada. */
  onClose: (accepted: boolean) => void
}) {
  const id = useId()
  const queryClient = useQueryClient()
  const [reason, setReason] = useState("")
  const [days, setDays] = useState("30")
  const [scope, setScope] = useState<ImageExceptionRequest["scope"]>(blueprintId ? "blueprint" : "agent")
  const [agent, setAgent] = useState(agents[0]?.value ?? "")
  const [kind, setKind] = useState<ImageExceptionRequest["kind"]>(
    finding || !blueprintId ? "vulnerability" : "unverified"
  )
  const [vulnId, setVulnId] = useState(finding?.id ?? "")
  const [pkg, setPkg] = useState(finding?.package ?? "")
  const [today] = useState(() => Date.now())
  const count = Number(days)
  const flaw = kind === "vulnerability"
  const valid =
    reason.trim().length >= MIN_REASON &&
    Number.isInteger(count) &&
    count >= 1 &&
    count <= MAX_DAYS &&
    (!flaw || (vulnId.trim() !== "" && pkg.trim() !== "")) &&
    (!!blueprintId || agent !== "")
  const create = useMutation({
    mutationFn: () =>
      api.createImageException({
        scope,
        targetId: { blueprint: blueprintId, agent, organization: undefined }[scope],
        kind,
        vulnId: flaw ? vulnId.trim() : undefined,
        package: flaw ? pkg.trim() : undefined,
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
      aria-label={
        finding
          ? `Exceção para ${finding.id} em ${finding.package}`
          : blueprintId
            ? "Exceção para a imagem não verificada"
            : "Exceção para um agente"
      }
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
        {!blueprintId && (
          <>
            <Field>
              <FieldLabel htmlFor={`${id}-agent`}>Agente</FieldLabel>
              <OptionSelect id={`${id}-agent`} autoFocus options={agents} value={agent} onChange={setAgent} />
            </Field>
            <Field>
              <FieldLabel htmlFor={`${id}-kind`}>O que aceitar</FieldLabel>
              <OptionSelect
                id={`${id}-kind`}
                options={[
                  { value: "vulnerability", label: "Uma falha" },
                  { value: "unverified", label: "A imagem não verificada" },
                ]}
                value={kind}
                onChange={(v) => setKind(v as typeof kind)}
              />
            </Field>
            {flaw && (
              <div className="grid gap-4 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor={`${id}-vuln`}>Falha</FieldLabel>
                  <Input
                    id={`${id}-vuln`}
                    maxLength={100}
                    spellCheck={false}
                    autoCapitalize="none"
                    className="font-mono pointer-coarse:h-11"
                    placeholder="CVE-2099-0002"
                    aria-describedby={`${id}-vuln-help`}
                    value={vulnId}
                    onChange={(e) => setVulnId(e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor={`${id}-package`}>Pacote</FieldLabel>
                  <Input
                    id={`${id}-package`}
                    maxLength={300}
                    spellCheck={false}
                    autoCapitalize="none"
                    className="font-mono pointer-coarse:h-11"
                    placeholder="lodash"
                    aria-describedby={`${id}-vuln-help`}
                    value={pkg}
                    onChange={(e) => setPkg(e.target.value)}
                  />
                </Field>
                <FieldDescription id={`${id}-vuln-help`} className="sm:col-span-2">
                  Copie os dois como estão no erro da instalação do agente ou da sandbox que não abriu.
                </FieldDescription>
              </div>
            )}
          </>
        )}
        <Field>
          <FieldLabel htmlFor={`${id}-reason`}>Por que aceitar</FieldLabel>
          <Textarea
            id={`${id}-reason`}
            autoFocus={!!blueprintId}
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
