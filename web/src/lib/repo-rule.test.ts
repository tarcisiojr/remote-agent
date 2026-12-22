import { expect, it } from "vitest"

import { addEntry, covers, isAddress, parseRepoEntry, sameRule } from "./repo-rule"

it("compara por segmento, sem diferenciar maiúsculas", () => {
  expect(covers("gitlab.com/acme", "gitlab.com/Acme/api")).toBe(true)
  expect(covers("gitlab.com/acme", "gitlab.com/acme")).toBe(true)
  expect(covers("gitlab.com/acme", "gitlab.com/acme-interno/api")).toBe(false)
  expect(covers("gitlab.com/acme/api", "gitlab.com/acme")).toBe(false)
})

it("reconhece a mesma lista em outra ordem, sem confundir vazia com todos", () => {
  const only = (...entries: string[]) => ({ all: false, only: entries })
  expect(sameRule(only("a/b", "c/d"), only("C/d", "a/b"))).toBe(true)
  expect(sameRule(only("a/b"), only("a/c"))).toBe(false)
  expect(sameRule(only(), { all: true, only: [] })).toBe(false)
})

it.each([
  ["https://gitlab.com/acme/api.git/", undefined, "gitlab.com/acme/api"],
  ["localhost/acme", undefined, "localhost/acme"],
  ["git.example.com:8443/acme", undefined, "git.example.com:8443/acme"],
  ["acme/api", "gitlab.com", "gitlab.com/acme/api"],
  ["acme/api", undefined, null],
  ["gitlab.com", "gitlab.com", null],
  ["  ", "gitlab.com", null],
  ["acme.io/api", "gitlab.com", "gitlab.com/acme.io/api"],
  ["https://github.com/acme", "gitlab.com", "github.com/acme"],
  ["git.example.com/acme", "git.example.com:8443", "git.example.com/acme"],
  ["gitlab/acme", "gitlab", "gitlab/acme"],
  ["acme/api", "gitlab", "gitlab/acme/api"],
  ["https://gitlab/acme", undefined, "https://gitlab/acme"],
  ["https://gitlab", undefined, null],
])("lê a entrada %j na lista de %j", (text, host, want) => {
  expect(parseRepoEntry(text, host)).toBe(want)
})

it("a entrada de um servidor sem ponto vale para o repositório dele", () => {
  expect(covers("https://gitlab/acme", "gitlab/acme/api")).toBe(true)
  expect(addEntry(["https://gitlab/acme/api", "gitlab.com/x"], "https://gitlab/acme")).toEqual([
    "gitlab.com/x",
    "https://gitlab/acme",
  ])
})

it("distingue um endereço de um termo", () => {
  for (const text of ["https://gitlab.com", "http://x", "gitlab.com/acme", "localhost:8080/acme"]) {
    expect(isAddress(text), text).toBe(true)
  }
  for (const text of ["", "acme", "acme/api", "meu.site"]) {
    expect(isAddress(text), text).toBe(false)
  }
})
