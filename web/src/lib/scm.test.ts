import { expect, it } from "vitest"

import { parseUsernames, repoProvider, SCM } from "./scm"

it("reconhece o servidor do repositório e usa o termo certo", () => {
  expect(SCM[repoProvider("https://github.com/a/b")].short).toBe("PR")
  expect(SCM[repoProvider("https://gitlab.com/a/b", "https://github.com")].short).toBe("MR")
})

it("reconhece um GitHub Enterprise Server só pelo endereço conectado", () => {
  expect(repoProvider("https://git.empresa.com/a/b", "https://git.empresa.com")).toBe("github")
  expect(repoProvider("https://git.empresa.com/a/b", "https://github.com")).toBe("gitlab")
  expect(repoProvider("https://github.com/a/b", "https://git.empresa.com")).toBe("github")
})

it("não confunde hosts parecidos nem endereços inválidos", () => {
  expect(repoProvider("https://github.com.evil.com/a/b", "https://github.com")).toBe("gitlab")
  expect(repoProvider("", "")).toBe("gitlab")
})

it("separa os usuários como a pessoa os digitar", () => {
  expect(parseUsernames("@ana, bia;caio\n Ana ")).toEqual(["ana", "bia", "caio"])
  expect(parseUsernames(" , ")).toEqual([])
})
