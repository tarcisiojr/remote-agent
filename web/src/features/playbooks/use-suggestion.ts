import { useState } from "react"

/**
 * Aproveita num campo o que o playbook sugere. O que a pessoa escolheu vale mais, e
 * trocar de playbook, ou ficar sem nenhum, desfaz a sugestão do anterior.
 */
export function useSuggestion(value: string, empty: string, set: (value: string) => void) {
  const [given, setGiven] = useState<string>()
  return (next?: string) => {
    const own = value === given ? empty : value
    const taken = own === empty && next ? next : undefined
    setGiven(taken)
    if ((taken ?? own) !== value) set(taken ?? own)
  }
}
