import type { ComposedSkill, ProfileItem, ProfileLayer, ProfileLevel } from "./api"

/** O arquivo que toda skill tem: diz o nome, quando usar e o que fazer. */
export const SKILL_FILE = "SKILL.md"
export const INSTRUCTIONS_FILE = "instructions.md"

export const INSTRUCTIONS_EXAMPLE = `- Escreva commits e comentários em português.
- Antes de abrir um MR, rode os testes e diga no texto o que não foi testado.
- Não adicione dependências sem explicar por quê.`

export const SKILL_EXAMPLE = `---
name: revisar-migracao
description: Revisa uma migração de banco antes do MR. Use quando a mudança criar ou alterar um arquivo de migração.
---

1. Confira se a migração só vai para frente e tem valor padrão para as colunas novas.
2. Procure operações que travam a tabela, como criar índice sem CONCURRENTLY.
3. Rode a migração num banco vazio e num com dados.
4. Liste no MR o que encontrou e como voltar atrás.
`

/** De quem é o perfil, em palavras; `team` é o nome do time, quando se sabe. */
export function levelLabel(level: ProfileLevel, team?: string): string {
  if (level === "organization") return "Organização"
  if (level === "team") return team ? `Time ${team}` : "Time"
  return "Seu perfil"
}

/** O nome no cabeçalho do SKILL.md, para achar a skill que uma importação atualiza. */
export function skillName(files: Record<string, string>): string {
  const header = /^---\r?\n([\s\S]*?)\r?\n---/.exec(files[SKILL_FILE] ?? "")?.[1] ?? ""
  return (/^name:\s*(.+?)\s*$/m.exec(header)?.[1] ?? "").replace(/^(["'])(.*)\1$/, "$2")
}

/** Os mesmos arquivos, com outro nome no cabeçalho do SKILL.md. */
export function renameSkill(files: Record<string, string>, name: string): Record<string, string> {
  const text = files[SKILL_FILE] ?? ""
  const end = text.indexOf("\n---", 3)
  const header = text.slice(0, end).replace(/^name:.*$/m, `name: ${name}`)
  return end < 0 ? { ...files } : { ...files, [SKILL_FILE]: header + text.slice(end) }
}

/** Arquivos na ordem de leitura: o SKILL.md antes. */
export function sortedFiles(files: Record<string, string>): string[] {
  return Object.keys(files).sort((a, b) => Number(b === SKILL_FILE) - Number(a === SKILL_FILE) || a.localeCompare(b))
}

/** O que há de errado com o caminho de um arquivo novo, ou nada. O servidor confere de novo. */
export function filePathError(path: string, existing: string[]): string | null {
  if (path === "") return null
  if (existing.some((p) => p.toLowerCase() === path.toLowerCase())) return "Já existe um arquivo com esse caminho."
  if (path.split("/").some((part) => part === "" || part.startsWith("."))) {
    return "Use um caminho como referencias/api.md, sem ponto no começo dos nomes."
  }
  return null
}

/** Por que uma skill não chega ao agente; vazio quando chega. */
export function skillStateLabel(skill: ComposedSkill, all: ComposedSkill[], team?: string): string {
  switch (skill.state) {
    case "disabled":
      return "desligada"
    case "dismissed":
      return "dispensada por você"
    case "blocked":
      return skill.commands ? "fora: as regras não aceitam comandos" : "fora: as regras não aceitam skills pessoais"
    case "hidden": {
      const byTeam = all.find((s) => s.id === skill.hiddenBy)?.level === "team"
      return `escondida pela ${byTeam ? `do time${team ? ` ${team}` : ""}` : "da organização"}`
    }
    default:
      return ""
  }
}

/** Em que ordem as partes valem. */
const LEVELS: ProfileLevel[] = ["organization", "team", "person"]

/** O que uma sandbox recebeu, por nível: "instruções, revisar-migracao". */
export function layersByLevel(
  layers: ProfileLayer[]
): { level: ProfileLevel; instructions: boolean; skills: string[]; mcpServers: string[] }[] {
  return LEVELS.map((level) => {
    const own = layers.filter((l) => l.level === level)
    return {
      level,
      instructions: own.some((l) => l.kind === "instructions"),
      skills: own.filter((l) => l.kind === "skill").map((l) => l.name),
      mcpServers: own.filter((l) => l.kind === "mcp").map((l) => l.name),
    }
  }).filter((l) => l.instructions || l.skills.length + l.mcpServers.length > 0)
}

/** "3 KB"; abaixo de 1 KB, em bytes. */
export function formatSize(bytes: number): string {
  return bytes < 1024 ? `${bytes} B` : `${Math.ceil(bytes / 1024)} KB`
}

/** Quem salvou a versão em vigor e quando. */
export function savedBy(item: Pick<ProfileItem, "version" | "authorName" | "savedAt">): string {
  const at = new Date(item.savedAt).toLocaleString("pt-BR", { dateStyle: "short", timeStyle: "short" })
  return `versão ${item.version}, por ${item.authorName || "pessoa removida"} em ${at}`
}
