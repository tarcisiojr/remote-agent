import { expect, it } from "vitest"

import { loginErrorMessage } from "./login-error"

it("explica por que o login não terminou", () => {
  expect(loginErrorMessage("")).toBeNull()
  expect(loginErrorMessage("?connection_error=session")).toContain("conecte a conta de novo")
  expect(loginErrorMessage("?connection_error=other")).toBeNull()
  expect(loginErrorMessage("?login_error=not_allowed")).toContain("não tem acesso")
  expect(loginErrorMessage("?login_error=<script>")).toBe(loginErrorMessage("?login_error=failed"))
})
