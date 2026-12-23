import type { Blueprint } from "@/lib/api"
import { repoName } from "@/lib/repo-rule"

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

/**
 * Se a escolha pode trazer um workspace já pronto, que mantém o branch dele. No
 * automático, o agente pode ter escolhido um salvo deste repositório ou um sem
 * repositório marcado. Sem a lista, não dá para descartar.
 */
export function mayKeepBranch(id: string, repoUrl: string, list?: Blueprint[]): boolean {
  if (!list) return true
  const repo = repoName(repoUrl).toLowerCase()
  return list.some(
    (b) => b.source === "snapshot" && (id === AUTO_BLUEPRINT ? !b.repo || b.repo.toLowerCase() === repo : b.id === id)
  )
}
