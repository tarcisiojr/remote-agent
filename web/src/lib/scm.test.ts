import { expect, it } from "vitest"

import { parseScopes, parseUsernames, repoProvider, SCM } from "./scm"

const own = { provider: "github", baseUrl: "https://git.example.com" } as const

it("reconhece o servidor do repositório e usa o termo certo", () => {
  expect(SCM[repoProvider("https://github.com/a/b")].short).toBe("PR")
  expect(SCM[repoProvider("https://gitlab.com/a/b", [own])].short).toBe("MR")
})

it("reconhece um GitHub Enterprise Server só pelo endereço conectado", () => {
  expect(repoProvider("https://git.example.com/a/b", [own])).toBe("github")
  expect(repoProvider("https://git.example.com/a/b")).toBe("gitlab")
  expect(repoProvider("https://github.com/a/b", [own])).toBe("github")
})

it("não confunde hosts parecidos nem endereços inválidos", () => {
  expect(repoProvider("https://git.example.com.evil.com/a/b", [own])).toBe("gitlab")
  expect(repoProvider("", [{ provider: "github", baseUrl: "" }])).toBe("gitlab")
})

it("separa os usuários como a pessoa os digitar", () => {
  expect(parseUsernames("@ana, bia;caio\n Ana ")).toEqual(["ana", "bia", "caio"])
  expect(parseUsernames(" , ")).toEqual([])
})

it("separa os grupos sem barras sobrando nem repetição", () => {
  expect(parseScopes(" /acme/, acme/web;acme ")).toEqual(["acme", "acme/web"])
  expect(parseScopes(" , / ")).toEqual([])
})
