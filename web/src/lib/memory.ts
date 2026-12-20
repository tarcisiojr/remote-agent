import type { Memory } from "./api/types"

/** Notas de um repositório; repo vazio reúne as que valem para todos. */
export interface MemoryGroup {
  repo: string
  notes: Memory[]
}

/** Agrupa por repositório, com as gerais primeiro, só o que contém todas as palavras buscadas. */
export function groupMemories(notes: Memory[], query: string): MemoryGroup[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  const groups = new Map<string, Memory[]>()
  for (const note of notes) {
    const text = `${note.repo}\n${note.title}\n${note.summary}`.toLowerCase()
    if (words.every((w) => text.includes(w))) {
      groups.set(note.repo, [...(groups.get(note.repo) ?? []), note])
    }
  }
  return [...groups]
    .map(([repo, list]) => ({ repo, notes: list }))
    .sort((a, b) => a.repo.localeCompare(b.repo))
}
