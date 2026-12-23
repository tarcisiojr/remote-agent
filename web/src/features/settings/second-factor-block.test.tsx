import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { SecondFactorBlock } from "./second-factor-block"

const { api, toast } = vi.hoisted(() => ({
  api: {
    getSecondFactor: vi.fn(),
    startSecondFactor: vi.fn(),
    confirmSecondFactor: vi.fn(),
    renewRecoveryCodes: vi.fn(),
    disableSecondFactor: vi.fn(),
  },
  toast: { success: vi.fn(), error: vi.fn() },
}))
vi.mock("@/lib/api", () => ({ api }))
vi.mock("sonner", () => ({ toast }))

const on = { enabled: true, since: "2026-12-01T12:00:00Z", recoveryLeft: 9, required: false }

beforeEach(() => {
  vi.resetAllMocks()
  api.getSecondFactor.mockResolvedValue({ enabled: false, recoveryLeft: 0, required: false })
  api.startSecondFactor.mockResolvedValue({ secret: "ABCDEFGH", uri: "otpauth://totp/x?secret=ABCDEFGH" })
  api.confirmSecondFactor.mockResolvedValue({ recoveryCodes: ["aaaa-1111"] })
})

const click = async (name: string) => userEvent.click(await screen.findByRole("button", { name }))

it("liga: senha, chave, código e, uma vez só, os códigos de recuperação", async () => {
  renderWithQuery(<SecondFactorBlock hasTokens />)
  await click("Ligar segundo fator")
  expect(screen.queryByLabelText("Código do aplicativo")).toBeNull()
  await userEvent.type(screen.getByLabelText("Sua senha"), "minha-senha{Enter}")
  expect(await screen.findByRole("img", { name: /QR code/ })).toBeTruthy()
  expect(api.startSecondFactor).toHaveBeenCalledWith("minha-senha", "")

  await userEvent.click(screen.getByRole("checkbox", { name: /tokens de API/ }))
  api.getSecondFactor.mockResolvedValue(on)
  await userEvent.type(screen.getByLabelText("Código do aplicativo"), "123456{Enter}")
  expect(await screen.findByText("aaaa-1111")).toBeTruthy()
  expect(api.confirmSecondFactor).toHaveBeenCalledWith("123456", true)
  await click("Já guardei")
  expect(screen.queryByText("aaaa-1111")).toBeNull()
  expect(await screen.findByText(/Ligado desde 1 de dezembro de 2026/)).toBeTruthy()
})

it("mostra o erro do código sem perder a chave, e deixa desistir", async () => {
  api.confirmSecondFactor.mockRejectedValue(new Error("código incorreto"))
  renderWithQuery(<SecondFactorBlock hasTokens={false} />)
  await click("Ligar segundo fator")
  await userEvent.type(screen.getByLabelText("Sua senha"), "s{Enter}")
  await userEvent.type(await screen.findByLabelText("Código do aplicativo"), "123456{Enter}")
  expect(await screen.findByText("código incorreto")).toBeTruthy()
  expect(screen.getByText("ABCD EFGH")).toBeTruthy()
  expect(screen.queryByRole("checkbox")).toBeNull()
  await click("Cancelar")
  expect(screen.getByText("Desligado")).toBeTruthy()
})

it("para mudar o que já está ligado, pede a senha e o código atual", async () => {
  api.getSecondFactor.mockResolvedValue({ ...on, recoveryLeft: 1 })
  api.renewRecoveryCodes.mockRejectedValueOnce(new Error("senha atual incorreta"))
  api.renewRecoveryCodes.mockResolvedValue({ recoveryCodes: ["cccc-3333"] })
  renderWithQuery(<SecondFactorBlock hasTokens={false} />)
  expect(await screen.findByText(/Resta 1 código de recuperação. Gere outros/)).toBeTruthy()
  await click("Gerar códigos de recuperação")
  const submit = screen.getByRole("button", { name: "Gerar códigos novos" })
  await userEvent.type(screen.getByLabelText("Sua senha"), "s")
  expect(submit).toBeDisabled()
  await userEvent.type(screen.getByLabelText("Código do aplicativo"), "123456")
  await userEvent.click(submit)
  expect(await screen.findByText("senha atual incorreta")).toBeTruthy()
  await userEvent.click(submit)
  expect(await screen.findByText("cccc-3333")).toBeTruthy()
  expect(api.renewRecoveryCodes).toHaveBeenLastCalledWith("s", "123456")
})

it("desliga", async () => {
  api.getSecondFactor.mockResolvedValue({ ...on, recoveryLeft: 0 })
  api.disableSecondFactor.mockResolvedValue(undefined)
  renderWithQuery(<SecondFactorBlock hasTokens={false} />)
  expect(await screen.findByText(/Você não tem mais códigos/)).toBeTruthy()
  await click("Desligar")
  await userEvent.type(screen.getByLabelText("Sua senha"), "s")
  await userEvent.type(screen.getByLabelText("Código do aplicativo"), "123456{Enter}")
  await waitFor(() => expect(api.disableSecondFactor).toHaveBeenCalledWith("s", "123456"))
  expect(toast.success).toHaveBeenCalledWith("Segundo fator desligado")
})

it("não oferece desligar quando a organização exige", async () => {
  api.getSecondFactor.mockResolvedValue({ ...on, required: true })
  renderWithQuery(<SecondFactorBlock hasTokens={false} />)
  expect(await screen.findByText(/A organização o exige/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Desligar" })).toBeNull()
  expect(screen.getByRole("button", { name: "Trocar de aplicativo" })).toBeTruthy()
})

it("avisa quando não consegue ler, e tenta de novo", async () => {
  api.getSecondFactor.mockRejectedValueOnce(new Error("fora do ar"))
  renderWithQuery(<SecondFactorBlock hasTokens={false} />)
  expect(await screen.findByText("fora do ar")).toBeTruthy()
  await click("Tentar de novo")
  expect(await screen.findByText("Desligado")).toBeTruthy()
})
