import { expect, it } from "vitest"

import { reaches, typedHost } from "./network-hosts"

it.each([
  ["https://PyPI.org/simple?x=1", "pypi.org"],
  ["*.Exemplo.com", ".exemplo.com"],
  [".exemplo.com.", ".exemplo.com"],
  ["repo.example.com:8443", "repo.example.com"],
  ["localhost", ""],
  ["10.0.0.1", ""],
  ["a b.com", ""],
  ["", ""],
])("lê %j como %j", (raw, host) => expect(typedHost(raw)).toBe(host))

it("acha o destino dentro dos liberados, nos dois sentidos", () => {
  expect(reaches([".github.com"], "api.github.com")).toBe(true)
  expect(reaches([".github.com"], "github.com")).toBe(true)
  expect(reaches(["api.github.com"], ".github.com")).toBe(true)
  expect(reaches([".github.com"], "evilgithub.com")).toBe(false)
  expect(reaches(["github.com"], "api.github.com")).toBe(false)
})
