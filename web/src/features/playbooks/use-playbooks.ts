import { useState } from "react"
import { useMutation, useQuery } from "@tanstack/react-query"

import { api, type Playbook, type UsablePlaybook } from "@/lib/api"
import { initialValues, missingFields, playbooksFor } from "@/lib/playbooks"
import { queryKeys } from "@/lib/query-keys"

/** Os playbooks que a pessoa pode usar. */
export function usePlaybooks(enabled = true) {
  return useQuery({ queryKey: queryKeys.playbooks, queryFn: () => api.listPlaybooks(), enabled })
}

/** O pedido que a primeira sessão da sandbox ainda não usou. */
export function useSandboxPrompt(sandboxId: string, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.sandboxPrompt(sandboxId),
    queryFn: () => api.getSandboxPrompt(sandboxId),
    enabled,
  })
}

/**
 * Escolher um playbook, preenchê-lo e ler o pedido pronto. O texto vem do
 * servidor, a pessoa pode mudá-lo, e é ele que vai: mexer num campo o descarta.
 */
export function usePlaybookPrompt(teamId: string, enabled: boolean) {
  const query = usePlaybooks(enabled)
  const list = playbooksFor(query.data ?? [], teamId)
  const [id, setId] = useState("")
  const [values, setValues] = useState<Record<string, string>>({})
  const [text, setText] = useState<string | null>(null)
  const chosen = list.find((p) => p.id === id)
  const render = useMutation({
    mutationFn: (p: { id: string; version: number; values: Record<string, string> }) =>
      api.renderPlaybook(p.id, { version: p.version, values: p.values, teamId }),
  })
  const show = (p: UsablePlaybook, filled: Record<string, string>) =>
    // Uma resposta atrasada não troca o texto de outra escolha.
    render.mutate({ id: p.id, version: p.version, values: filled }, { onSuccess: setText })
  const reset = () => {
    setId("")
    setValues({})
    setText(null)
    render.reset()
  }
  return {
    query,
    list,
    chosen,
    values,
    text,
    setText,
    error: render.error,
    pending: render.isPending,
    missing: chosen ? missingFields(chosen.playbook, values) : [],
    /** Nada escolhido, ou o texto final já está na tela. */
    ready: !chosen || !!text?.trim(),
    request: chosen && text !== null ? { prompt: text, playbookId: chosen.id } : {},
    choose: (next: string): Playbook | undefined => {
      reset()
      const p = list.find((o) => o.id === next)
      if (!p) return undefined
      const filled = initialValues(p.playbook)
      setId(next)
      setValues(filled)
      // Sem campos, não há o que preencher antes de ler.
      if (p.playbook.fields.length === 0) show(p, filled)
      return p.playbook
    },
    setValue: (key: string, value: string) => {
      setValues({ ...values, [key]: value })
      setText(null)
      render.reset()
    },
    show: () => chosen && show(chosen, values),
    reset,
  }
}

export type PlaybookPrompt = ReturnType<typeof usePlaybookPrompt>
