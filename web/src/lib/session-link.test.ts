import { beforeEach, expect, it } from "vitest"

import { parseSessionLink, rememberLink, sessionHash, takeLink } from "./session-link"

beforeEach(() => sessionStorage.clear())

it("lê e escreve o endereço de uma sessão", () => {
  expect(parseSessionLink("#/sandbox/sbx-1")).toEqual({ sandboxId: "sbx-1" })
  const link = { sandboxId: "sbx-1", name: "issue 7/b" }
  expect(parseSessionLink(sessionHash(link))).toEqual(link)
})

it.each(["", "#/outra", "#/sandbox/", "#/sandbox/../x", "#/sandbox/sbx-1/%E0%A4%A"])("ignora %s", (hash) => {
  expect(parseSessionLink(hash)).toBeNull()
})

it("guarda o endereço até depois do login, uma vez só", () => {
  rememberLink("#/sandbox/sbx-1")
  rememberLink("")
  expect(takeLink()).toEqual({ sandboxId: "sbx-1" })
  expect(takeLink()).toBeNull()
})
