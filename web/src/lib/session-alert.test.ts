import { describe, expect, it } from "vitest"

import { requestedSecret, toAlertView } from "./session-alert"

const at = "2026-12-20T12:00:00Z"
const later = new Date("2026-12-20T12:01:00Z")

describe("toAlertView", () => {
  it("mantém o que espera uma ação mesmo depois de visto", () => {
    expect(toAlertView({ kind: "approval", text: "Bash: make", at }, later)).toEqual({
      kind: "approval",
      text: "Bash: make",
      at: new Date(at),
      waiting: true,
    })
  })

  it("esconde o fim do trabalho depois de visto", () => {
    expect(toAlertView({ kind: "done", at }, undefined)).toMatchObject({ waiting: false, text: "" })
    expect(toAlertView({ kind: "done", at }, new Date("2026-12-20T11:00:00Z"))).toBeDefined()
    expect(toAlertView({ kind: "done", at }, later)).toBeUndefined()
  })

  it("explica os erros conhecidos e repassa os demais", () => {
    expect(toAlertView({ kind: "error", text: "authentication_failed", at }, later)?.text).toContain("/login")
    expect(toAlertView({ kind: "error", text: "novo_erro", at }, later)?.text).toBe("novo_erro")
    expect(toAlertView({ kind: "error", at }, later)?.text).toBe("")
  })

  it("ignora ausência e motivos desconhecidos", () => {
    expect(toAlertView(undefined, undefined)).toBeUndefined()
    expect(toAlertView({ kind: "outro", at }, undefined)).toBeUndefined()
  })
})

describe("requestedSecret", () => {
  const alert = (kind: "question" | "approval", text: string) => ({ kind, text, at: later, waiting: true })
  it("lê o nome pedido com ou sem motivo, só em perguntas", () => {
    expect(requestedSecret(alert("question", "Pede a variável NPM_TOKEN: publicar"))).toBe("NPM_TOKEN")
    expect(requestedSecret(alert("question", "Pede a variável _X"))).toBe("_X")
    expect(requestedSecret(alert("question", "Pede a variável NPM_TOKENS2x"))).toBeNull()
    expect(requestedSecret(alert("question", "Posso seguir?"))).toBeNull()
    expect(requestedSecret(alert("approval", "Pede a variável NPM_TOKEN"))).toBeNull()
    expect(requestedSecret(undefined)).toBeNull()
  })
})
