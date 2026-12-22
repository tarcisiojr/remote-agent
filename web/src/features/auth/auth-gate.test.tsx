import { render, screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { AuthGate, useMe } from "./auth-gate"

const { api } = vi.hoisted(() => ({
  api: { me: vi.fn(), getLoginOptions: vi.fn(), getProductName: vi.fn(), loginWithPassword: vi.fn() },
}))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))

const { ApiError } = await import("@/lib/api")

function Hello() {
  return <p>Olá, {useMe().name}</p>
}

beforeEach(() => {
  vi.clearAllMocks()
  window.history.replaceState(null, "", "/")
  api.getProductName.mockResolvedValue("")
  api.getLoginOptions.mockResolvedValue({ local: true, sso: true, providers: [{ id: "lp-1", name: "Google" }] })
})

it("mostra a aplicação para quem já entrou", async () => {
  api.me.mockResolvedValue({ id: "u", name: "Ana", email: "a@x", role: "dev" })
  renderWithQuery(
    <AuthGate>
      <Hello />
    </AuthGate>
  )
  expect(screen.getByLabelText("Carregando")).toBeTruthy()
  expect(await screen.findByText("Olá, Ana")).toBeTruthy()
})

it("exige o AuthGate para saber quem entrou", () => {
  vi.spyOn(console, "error").mockImplementation(() => {})
  expect(() => render(<Hello />)).toThrow(/dentro de AuthGate/)
})

it("avisa quando o servidor está fora do ar e tenta de novo", async () => {
  api.me.mockRejectedValueOnce(new Error("rede")).mockResolvedValue({ id: "u", name: "Ana" })
  renderWithQuery(
    <AuthGate>
      <Hello />
    </AuthGate>
  )
  expect(await screen.findByRole("img", { name: "Remote Agents" })).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  expect(await screen.findByText("Olá, Ana")).toBeTruthy()
})

it("entra com e-mail e senha, trocando a senha no primeiro acesso", async () => {
  api.me.mockRejectedValue(new ApiError(401, "unauthenticated", "entre"))
  api.getProductName.mockResolvedValue("Agentes da Empresa")
  api.loginWithPassword
    .mockRejectedValueOnce(new ApiError(401, "invalid_credentials", "e-mail ou senha incorretos"))
    .mockRejectedValueOnce(new ApiError(403, "password_change_required", "troque a senha"))
    .mockResolvedValue(undefined)
  renderWithQuery(
    <AuthGate>
      <Hello />
    </AuthGate>
  )
  expect(await screen.findByRole("heading", { name: "Agentes da Empresa" })).toBeTruthy()
  await screen.findByText("Entrar com SSO")
  expect(document.title).toBe("Agentes da Empresa")
  expect(screen.getByText("Entrar com SSO").closest("a")!.getAttribute("href")).toBe("/api/auth/login")
  expect(screen.getByText("Entrar com Google").closest("a")!.getAttribute("href")).toContain("provider=lp-1")

  await userEvent.type(screen.getByLabelText("E-mail"), "ana@x.com")
  await userEvent.type(screen.getByLabelText("Senha"), "errada{Enter}")
  expect(await screen.findByText("e-mail ou senha incorretos")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Mostrar senha" }))
  expect((screen.getByLabelText("Senha") as HTMLInputElement).type).toBe("text")

  await userEvent.click(screen.getByRole("button", { name: "Entrar" }))
  const next = await screen.findByLabelText("Nova senha")
  await userEvent.type(next, "uma-senha-nova-longa{Enter}")
  await waitFor(() =>
    expect(api.loginWithPassword).toHaveBeenLastCalledWith("ana@x.com", "errada", "uma-senha-nova-longa")
  )
})

it("mostra o erro que voltou do provedor e só os provedores quando não há senha", async () => {
  window.history.replaceState(null, "", "/?login_error=denied")
  api.me.mockRejectedValue(new ApiError(401, "unauthenticated", "entre"))
  api.getLoginOptions.mockResolvedValue({ local: false, sso: true, providers: [] })
  renderWithQuery(<AuthGate>x</AuthGate>)
  expect(await screen.findByText("Entrar com SSO")).toBeTruthy()
  expect(screen.getByRole("alert")).toBeTruthy()
  expect(window.location.search).toBe("")
  expect(screen.queryByLabelText("E-mail")).toBeNull()
})

it("avisa quando não consegue ler as formas de entrar", async () => {
  api.me.mockRejectedValue(new ApiError(401, "unauthenticated", "entre"))
  api.getLoginOptions
    .mockRejectedValueOnce(new Error("fora do ar"))
    .mockResolvedValue({ local: false, sso: false, providers: [] })
  renderWithQuery(<AuthGate>x</AuthGate>)
  expect(await screen.findByText("fora do ar")).toBeTruthy()
  await userEvent.click(screen.getByRole("button", { name: "Tentar de novo" }))
  await waitFor(() => expect(screen.queryByText("fora do ar")).toBeNull())
})
