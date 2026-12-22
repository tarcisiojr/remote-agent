import { describe, expect, it } from "vitest"

import type { Memory } from "./api/types"
import { groupMemories } from "./memory"

const note = (id: string, repo: string, title: string): Memory => ({
  id,
  repo,
  title,
  summary: "Como rodar",
  byAgent: true,
  can: [],
  createdAt: "",
  updatedAt: "",
})

describe("groupMemories", () => {
  const notes = [
    note("1", "gitlab.com/g/web", "Testes"),
    note("2", "", "Proxy"),
    note("3", "gitlab.com/g/web", "Build"),
  ]

  it("põe as gerais primeiro e mantém a ordem dentro do repositório", () => {
    const groups = groupMemories(notes, "")
    expect(groups.map((g) => g.repo)).toEqual(["", "gitlab.com/g/web"])
    expect(groups[1].notes.map((n) => n.id)).toEqual(["1", "3"])
  })

  it("busca por todas as palavras, inclusive no repositório", () => {
    expect(groupMemories(notes, "WEB testes").flatMap((g) => g.notes.map((n) => n.id))).toEqual(["1"])
    expect(groupMemories(notes, "nada")).toEqual([])
  })
})
