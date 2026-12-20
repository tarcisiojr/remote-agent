import { describe, expect, it } from "vitest"

import { authLink, findLinks, recentUrls } from "./terminal-links"

describe("findLinks", () => {
  it("acha os endereços e onde eles estão", () => {
    expect(findLinks(["veja https://a.com/x.", "(http://b.com/?q=1)", "nada https://"], 80)).toEqual([
      { url: "https://a.com/x", start: { row: 0, col: 5 }, end: { row: 0, col: 19 } },
      { url: "http://b.com/?q=1", start: { row: 1, col: 1 }, end: { row: 1, col: 17 } },
    ])
  })

  it("junta um endereço quebrado em várias linhas", () => {
    const rows = ["https://claude.ai/oa", "uth?code=true&state=", "abc123", "Cole o código:"]
    expect(findLinks(rows, 20)).toEqual([
      { url: "https://claude.ai/oauth?code=true&state=abc123", start: { row: 0, col: 0 }, end: { row: 2, col: 5 } },
    ])
  })

  it("para na borda quando não há continuação", () => {
    const only = (rows: string[], cols: number) => findLinks(rows, cols).map((l) => l.url)
    expect(only(["https://a.com", "outra"], 80)).toEqual(["https://a.com"])
    expect(only(["https://a.com", " outra"], 13)).toEqual(["https://a.com"])
    expect(only(["https://a.com"], 13)).toEqual(["https://a.com"])
  })
})

describe("recentUrls", () => {
  it("traz os mais recentes primeiro, sem repetir", () => {
    expect(recentUrls(findLinks(["https://a.com", "https://b.com", "https://a.com"], 80))).toEqual([
      "https://a.com",
      "https://b.com",
    ])
  })
})

describe("authLink", () => {
  const find = (...rows: string[]) => authLink(findLinks(rows, 200))

  it("reconhece o login de agentes diferentes", () => {
    for (const url of [
      "https://claude.com/cai/oauth/authorize?code=true",
      "https://auth.openai.com/oauth/authorize?client_id=x",
      "https://github.com/login/device",
      "https://accounts.google.com/o/oauth2/v2/auth?x=1",
      "https://app.exemplo.com/sign-in",
    ]) {
      expect(find(`Abra ${url}`)).toBe(url)
    }
  })

  it("ignora os demais links", () => {
    expect(find("https://github.com/org/repo/pull/1", "https://docs.com/?next=/login")).toBeNull()
    expect(find("sem links")).toBeNull()
  })
})
