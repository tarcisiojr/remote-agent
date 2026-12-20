import type { Blueprint } from "@/lib/api"

/** Valor que deixa a plataforma escolher o blueprint pelo repositório. */
export const AUTO_BLUEPRINT = "auto"

/** Opções do seletor, com a escolha automática primeiro. */
export function blueprintItems(list: Blueprint[] = []) {
  return [{ value: AUTO_BLUEPRINT, label: "Automático" }, ...list.map((b) => ({ value: b.id, label: b.name }))]
}

/** Explica a escolha abaixo do seletor. */
export function describeBlueprint(id: string, list: Blueprint[] = []): string {
  if (id !== AUTO_BLUEPRINT) {
    return list.find((b) => b.id === id)?.description ?? ""
  }
  const standard = list.find((b) => b.source === "builtin")?.name
  return `O que o agente preparou para o repositório. Sem um ainda, ${standard ?? "o padrão do catálogo"}.`
}
