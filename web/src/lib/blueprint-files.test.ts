import { describe, expect, it } from "vitest"

import { diffLines, dockerfileTemplate, toggleBuild } from "./blueprint-files"

describe("diffLines", () => {
  it("marca só as linhas que mudaram", () => {
    expect(diffLines("a\nb\nc\n", "a\nx\nc\nd\n").map((l) => `${l.kind[0]}${l.text}`)).toEqual([
      "sa",
      "rb",
      "ax",
      "sc",
      "ad",
    ])
  })

  it("trata arquivo novo, apagado e igual", () => {
    expect(diffLines("", "a")).toEqual([{ kind: "added", text: "a" }])
    expect(diffLines("a", "")).toEqual([{ kind: "removed", text: "a" }])
    expect(diffLines("", "")).toEqual([])
  })
})

describe("toggleBuild", () => {
  it("troca a imagem pelo Dockerfile e desfaz", () => {
    const build = toggleBuild('{"name": "A", "image": "x", "postStartCommand": "y"}', true)
    expect(JSON.parse(build!)).toEqual({ name: "A", build: { dockerfile: "Dockerfile" }, postStartCommand: "y" })
    expect(JSON.parse(toggleBuild(build!, false)!)).toEqual({ name: "A", postStartCommand: "y" })
    expect(JSON.parse(toggleBuild('{"name": "A", "image": "x"}', false)!)).toEqual({ name: "A", image: "x" })
  })

  it("não reescreve o que não consegue preservar", () => {
    expect(toggleBuild('{"name": "A"} // nota', true)).toBeNull()
    expect(toggleBuild("[]", true)).toBeNull()
  })
})

it("o Dockerfile inicial parte da imagem base e volta ao usuário dev", () => {
  expect(dockerfileTemplate("base:1")).toMatch(/^FROM base:1\n[\s\S]*USER dev\n$/)
})
