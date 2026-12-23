import { describe, expect, it } from "vitest"

import type { ComposedSkill, ProfileLayer } from "./api"
import {
  filePathError,
  formatSize,
  layersByLevel,
  levelLabel,
  savedBy,
  SKILL_EXAMPLE,
  skillName,
  skillStateLabel,
  sortedFiles,
} from "./profiles"

const skill = (p: Partial<ComposedSkill>) => ({ id: "s", level: "person", state: "active", ...p }) as ComposedSkill

describe("perfis", () => {
  it("lê o nome no cabeçalho do SKILL.md", () => {
    expect(skillName({ "SKILL.md": SKILL_EXAMPLE })).toBe("revisar-migracao")
    expect(skillName({ "SKILL.md": '---\r\nname: "x"\r\n---\r\n' })).toBe("x")
    expect(skillName({ "SKILL.md": "sem cabeçalho\nname: x" })).toBe("")
    expect(skillName({})).toBe("")
  })

  it("põe o SKILL.md antes e confere caminhos novos", () => {
    expect(sortedFiles({ "a.md": "", "SKILL.md": "", "b/c.md": "" })).toEqual(["SKILL.md", "a.md", "b/c.md"])
    expect(filePathError("", [])).toBeNull()
    expect(filePathError("ref/api.md", ["SKILL.md"])).toBeNull()
    expect(filePathError("skill.md", ["SKILL.md"])).toContain("Já existe")
    for (const path of ["../x", "/x", ".env", "a//b", "a/"]) expect(filePathError(path, [])).toContain("Use um caminho")
  })

  it("diz por que uma skill não chega ao agente", () => {
    const org = skill({ id: "o", level: "organization" })
    const team = skill({ id: "t", level: "team" })
    const all = [org, team]
    expect(skillStateLabel(org, all)).toBe("")
    expect(skillStateLabel(skill({ state: "disabled" }), all)).toBe("desligada")
    expect(skillStateLabel(skill({ state: "dismissed" }), all)).toBe("dispensada por você")
    expect(skillStateLabel(skill({ state: "blocked", commands: true }), all)).toContain("comandos")
    expect(skillStateLabel(skill({ state: "blocked" }), all)).toContain("skills pessoais")
    expect(skillStateLabel(skill({ state: "hidden", hiddenBy: "o" }), all)).toBe("escondida pela da organização")
    expect(skillStateLabel(skill({ state: "hidden", hiddenBy: "t" }), all, "Web")).toBe("escondida pela do time Web")
    expect(skillStateLabel(skill({ state: "hidden", hiddenBy: "t" }), all)).toBe("escondida pela do time")
  })

  it("resume o que a sandbox recebeu, na ordem em que vale", () => {
    const layers = [
      { level: "person", kind: "skill", name: "minha" },
      { level: "person", kind: "mcp", name: "docs" },
      { level: "organization", kind: "instructions", name: "" },
    ] as ProfileLayer[]
    expect(layersByLevel(layers)).toEqual([
      { level: "organization", instructions: true, skills: [], mcpServers: [] },
      { level: "person", instructions: false, skills: ["minha"], mcpServers: ["docs"] },
    ])
  })

  it("escreve nível, tamanho e autoria", () => {
    expect([levelLabel("organization"), levelLabel("team"), levelLabel("team", "Web"), levelLabel("person")]).toEqual([
      "Organização",
      "Time",
      "Time Web",
      "Seu perfil",
    ])
    expect([formatSize(512), formatSize(1025)]).toEqual(["512 B", "2 KB"])
    expect(savedBy({ version: 2, authorName: "", savedAt: "2026-12-20T12:00:00Z" })).toContain(
      "versão 2, por pessoa removida em"
    )
  })
})
