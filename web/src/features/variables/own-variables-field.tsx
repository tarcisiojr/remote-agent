import { useQuery } from "@tanstack/react-query"
import { TriangleAlertIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { LoadError } from "@/features/settings/load-error"
import { api, type Agent, type OwnVariablesMode, type VariableChoice } from "@/lib/api"
import { leftOut, VARIABLE_CHOICES } from "@/lib/own-variables"
import { queryKeys } from "@/lib/query-keys"
import { useOwnVariables } from "./use-own-variables"

const names = (list: string[]) => new Intl.ListFormat("pt-BR").format(list)

/** Quais variáveis da pessoa as tarefas de um gatilho ou agendamento recebem. */
export function OwnVariablesField({
  id,
  className,
  teamId,
  agent,
  existing,
  value,
  onChange,
}: {
  id: string
  className?: string
  teamId: string
  /** O das tarefas: ele pode precisar de uma chave que a escolha não leva. */
  agent?: Agent
  /** De quem é a escolha já salva: cada um a leva de um jeito às sandboxes abertas. */
  existing?: "trigger" | "schedule"
  value: VariableChoice
  onChange: (value: VariableChoice) => void
}) {
  const policy = useQuery({
    queryKey: queryKeys.policyOf(teamId),
    queryFn: () => api.getPolicy(teamId || undefined),
  })
  const rule = policy.data?.sandbox.taskVariables
  const off = rule?.value === false
  const chosen = value.names ?? []
  const missing = off ? [] : leftOut(value, agent?.env)
  /** O botão que decide some em seguida: o foco volta à escolha, e quem usa o teclado não se perde. */
  const decide = (choice: VariableChoice) => {
    onChange(choice)
    document.getElementById(id)?.focus()
  }
  return (
    <Field className={className}>
      <FieldLabel htmlFor={id}>Suas variáveis</FieldLabel>
      <OptionSelect
        id={id}
        describedBy={`${id}-help`}
        options={VARIABLE_CHOICES.map((o) =>
          off && o.value !== "none" ? { ...o, unavailable: "fora das regras de segurança" } : o
        )}
        value={value.mode}
        onChange={(mode) => onChange({ mode: mode as OwnVariablesMode, names: mode === "named" ? chosen : undefined })}
      />
      <FieldDescription id={`${id}-help`}>
        {off
          ? `As regras de segurança ${rule.origin === "team" ? "do time" : "da organização"} não deixam as tarefas receberem as suas variáveis, seja qual for a escolha.`
          : value.mode === "none"
            ? "O agente trabalha sem elas. Se precisar de uma, ele pede pelo nome, e você a libera só naquela sandbox."
            : "O agente lê os valores, e o texto de uma issue, comentário ou alerta pode influenciar o que ele faz com eles. Prefira credenciais com pouco acesso."}
      </FieldDescription>
      {value.mode === "named" && !off && (
        <Names id={id} chosen={chosen} onChange={(names) => onChange({ mode: "named", names })} />
      )}
      {missing.length > 0 && (
        <div className="flex flex-col items-start gap-2">
          <p className="flex items-start gap-2 text-sm text-pretty">
            <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />
            <span>
              {agent?.name} usa <span className="font-mono text-xs break-all">{names(missing)}</span>, e{" "}
              {missing.length === 1 ? "ela não vai" : "elas não vão"} nesta escolha.
            </span>
          </p>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => decide({ mode: "named", names: [...chosen, ...missing] })}
          >
            {missing.length === 1 ? "Incluir só ela" : "Incluir só elas"}
          </Button>
        </div>
      )}
      {value.unreviewed && !off && (
        <div className="flex flex-col items-start gap-2">
          <p className="flex items-start gap-2 text-sm text-pretty">
            <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />
            <span>Antes desta opção, as tarefas já recebiam todas, e isso não mudou. Escolha só as necessárias.</span>
          </p>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => decide({ mode: value.mode, names: value.names })}
          >
            Manter todas
          </Button>
        </div>
      )}
      <TeamVariables teamId={teamId} />
      {existing && !off && (
        <FieldDescription>
          {existing === "schedule"
            ? "A mudança vale também na sandbox deste agendamento já aberta, nas sessões novas. Tirar uma variável desfaz a liberação dela ali."
            : "Tirar uma variável vale também para as sandboxes já abertas, nas sessões novas, e desfaz a liberação dela ali. Incluir vale só para as próximas: numa já aberta, libere-a no menu da sandbox, em Variáveis."}
        </FieldDescription>
      )}
    </Field>
  )
}

function Names({ id, chosen, onChange }: { id: string; chosen: string[]; onChange: (names: string[]) => void }) {
  const saved = useOwnVariables()
  if (saved.isPending) return <Skeleton className="h-16 w-full" />
  if (saved.isError) {
    return <LoadError what="as suas variáveis" error={saved.error} onRetry={() => void saved.refetch()} />
  }
  const all = [...new Set([...saved.data.map((v) => v.name), ...chosen])].sort((a, b) => a.localeCompare(b))
  if (all.length === 0) {
    return (
      <FieldDescription>
        Você não tem nenhuma. Guarde a primeira em Configurações → Variáveis de ambiente.
      </FieldDescription>
    )
  }
  /** Onde ela vale, se não é em todos os repositórios. */
  const where = (name: string) => {
    const of = saved.data.filter((v) => v.name === name)
    if (of.length === 0) return "sem valor salvo"
    return of.some((v) => !v.repo) ? "" : of.length === 1 ? `só em ${of[0].repo}` : `só em ${of.length} repositórios`
  }
  return (
    <div role="group" aria-label="Variáveis que as tarefas recebem" className="flex flex-col gap-1">
      <div className="max-h-56 overflow-y-auto rounded-md border border-border px-3 py-1">
        {all.map((name) => (
          <label
            key={name}
            htmlFor={`${id}-${name}`}
            className="flex min-h-8 cursor-pointer items-center gap-2.5 py-1 text-sm pointer-coarse:min-h-11"
          >
            <Checkbox
              id={`${id}-${name}`}
              checked={chosen.includes(name)}
              onCheckedChange={(on) => onChange(on ? [...chosen, name] : chosen.filter((n) => n !== name))}
            />
            <span className="min-w-0">
              <span className="font-mono text-xs break-all">{name}</span>
              {where(name) && " "}
              {where(name) && <span className="text-xs break-all text-muted-foreground">{where(name)}</span>}
            </span>
          </label>
        ))}
      </div>
      {chosen.length === 0 && <FieldDescription>Marque ao menos uma, ou escolha Nenhuma.</FieldDescription>}
    </div>
  )
}

/** As do time não são da pessoa, e seguem outra regra: a escolha não as tira. */
function TeamVariables({ teamId }: { teamId: string }) {
  const list = useQuery({
    queryKey: queryKeys.teamVariables(teamId),
    queryFn: () => api.listTeamVariables(teamId),
    enabled: teamId !== "",
  })
  if (!list.data?.items.length) return null
  return (
    <FieldDescription>
      {list.data.enabled.value
        ? "As variáveis do time vão junto, seja qual for a escolha: quem decide é a regra Variáveis de time, em Segurança."
        : "As variáveis do time não vão: a regra Variáveis de time, em Segurança, está desligada."}
    </FieldDescription>
  )
}
