import { expect, it } from "vitest"

import { loginErrorMessage } from "./login-error"

it("explica por que o login não terminou", () => {
  expect(loginErrorMessage("")).toBeNull()
  expect(loginErrorMessage("?connection_error=session")).toContain("conecte a conta de novo")
  expect(loginErrorMessage("?connection_error=other")).toBeNull()
  expect(loginErrorMessage("?login_error=not_allowed")).toContain("não tem acesso")
  expect(loginErrorMessage("?login_error=<script>")).toBe(loginErrorMessage("?login_error=failed"))
})

it("diz o que fazer quando o provedor não confirmou o segundo fator", () => {
  expect(loginErrorMessage("?login_error=second_factor")).toMatch(/duas etapas na sua conta do provedor/)
})
