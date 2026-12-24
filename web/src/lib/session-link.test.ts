import { beforeEach, expect, it } from "vitest"

import {
  forgetSettings,
  noteSettings,
  parseSessionLink,
  rememberedSettings,
  rememberLink,
  rememberPlace,
  sessionHash,
  takeLink,
} from "./session-link"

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

it("lê e escreve o endereço de um convite, também depois do login", () => {
  const link = { shareId: "shrabc123" }
  expect(sessionHash(link)).toBe("#/compartilhada/shrabc123")
  expect(parseSessionLink("#/compartilhada/../x")).toBeNull()
  rememberLink(sessionHash(link))
  expect(takeLink()).toEqual(link)
})

it("lê e escreve o endereço de uma tarefa dividida", () => {
  const link = { splitId: "spl-abc123" }
  expect(sessionHash(link)).toBe("#/dividida/spl-abc123")
  expect(parseSessionLink(sessionHash(link))).toEqual(link)
  expect(parseSessionLink("#/dividida/../x")).toBeNull()
})

it("lê e escreve o endereço de um trabalho oferecido, também depois do login", () => {
  const link = { handoffId: "hof-abc123" }
  expect(sessionHash(link)).toBe("#/recebida/hof-abc123")
  expect(parseSessionLink("#/recebida/../x")).toBeNull()
  rememberLink(sessionHash(link))
  expect(takeLink()).toEqual(link)
})

it("guarda a seção das configurações só quando o login acaba", () => {
  noteSettings("secrets")
  expect(rememberedSettings()).toBeNull()
  rememberPlace("")
  expect(rememberedSettings()).toBe("secrets")
  forgetSettings()
  noteSettings(null)
  rememberPlace("#/sandbox/sbx-1")
  expect(rememberedSettings()).toBeNull()
  expect(takeLink()).toEqual({ sandboxId: "sbx-1" })
})
