import { useState } from "react"
import { useQuery } from "@tanstack/react-query"

import { OptionSelect } from "@/components/option-select"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { api } from "@/lib/api"
import { blockedBlueprints, blueprintItems, describeBlueprint } from "@/lib/blueprint-choice"
import { BLUEPRINT_SIZE, sizeOptions } from "@/lib/lifecycle"
import { queryKeys } from "@/lib/query-keys"

/** O blueprint de uma sandbox nova. */
export function BlueprintField({
  id,
  value,
  onChange,
}: {
  id: string
  value: string
  onChange: (blueprint: string) => void
}) {
  const blueprints = useQuery({ queryKey: queryKeys.blueprints, queryFn: () => api.listBlueprints() })
  const description = describeBlueprint(value, blueprints.data)
  const blocked = blockedBlueprints(blueprints.data)
  return (
    <Field>
      <FieldLabel htmlFor={id}>Blueprint</FieldLabel>
      <OptionSelect
        id={id}
        options={blueprintItems(blueprints.data)}
        value={value}
        onChange={onChange}
        placeholder={blueprints.isPending ? "Carregando…" : "Escolha um blueprint"}
      />
      {blueprints.isError && (
        <FieldError>Não foi possível carregar os blueprints: {blueprints.error.message}</FieldError>
      )}
      {description && <FieldDescription>{description}</FieldDescription>}
      {blocked && <FieldDescription>{blocked}</FieldDescription>}
    </Field>
  )
}

/** Os tamanhos que o time deixa escolher, e o escolhido. */
export function useSizeChoice(teamId: string, enabled = true) {
  const [chosen, setSize] = useState(BLUEPRINT_SIZE)
  const policy = useQuery({
    queryKey: queryKeys.policyOf(teamId),
    queryFn: () => api.getPolicy(teamId),
    enabled,
    staleTime: 60_000,
  })
  const sizes = policy.data?.sizes.value ?? []
  // Trocar de time pode tirar da lista o que já estava escolhido.
  const size = sizes.some((s) => s.name === chosen) ? chosen : BLUEPRINT_SIZE
  return { sizes, size, setSize, requested: size === BLUEPRINT_SIZE ? undefined : size }
}

export function SizeField({ id, choice }: { id: string; choice: ReturnType<typeof useSizeChoice> }) {
  if (choice.sizes.length === 0) {
    return null
  }
  return (
    <Field>
      <FieldLabel htmlFor={id}>Tamanho</FieldLabel>
      <OptionSelect id={id} options={sizeOptions(choice.sizes)} value={choice.size} onChange={choice.setSize} />
    </Field>
  )
}
