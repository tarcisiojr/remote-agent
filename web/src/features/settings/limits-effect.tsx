import { useQuery } from "@tanstack/react-query"
import { InfoIcon } from "lucide-react"

import { api, type ApiError, type Limits } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { useDebounced } from "@/lib/use-debounced"
import { effectTexts } from "./limits"

/** O que salvar os valores em edição faria com o que existe hoje. */
export function LimitsEffectNote({ draft }: { draft: Limits }) {
  const settled = useDebounced(draft, 300)
  const effect = useQuery({
    queryKey: queryKeys.limitsPreview(settled),
    queryFn: () => api.previewLimits(settled),
    retry: false,
  })
  const current = settled === draft && !effect.isFetching
  const texts = effect.data ? effectTexts(effect.data, settled) : []
  return (
    <div role="status" aria-busy={!current} className="flex min-h-5 gap-2 text-sm text-pretty text-muted-foreground">
      <InfoIcon aria-hidden className="mt-0.5 size-4 shrink-0" />
      {!current ? (
        <p>Calculando o efeito…</p>
      ) : effect.isError ? (
        <p>{effectError(effect.error as ApiError)}</p>
      ) : texts.length === 0 ? (
        <p>Salvar não muda nenhuma sandbox que existe hoje.</p>
      ) : (
        <ul className="flex flex-col gap-1 text-foreground">
          {texts.map((text) => (
            <li key={text}>{text}</li>
          ))}
        </ul>
      )}
    </div>
  )
}

/** Valor recusado se explica sozinho; o resto é falha da conta, não do valor. */
function effectError(error: ApiError): string {
  return error.code === "validation_failed"
    ? `Não dá para salvar assim: ${error.message}.`
    : "Não foi possível calcular o efeito sobre as sandboxes de hoje."
}
