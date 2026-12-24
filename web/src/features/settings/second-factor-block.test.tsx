import { screen, waitFor } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { ApiError } from "@/lib/api/types"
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
vi.mock("@/lib/api", async () => ({ ...(await import("@/lib/api/types")), api }))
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
  renderWithQuery(<SecondFactorBlock access={{ tokens: true, chats: true }} />)
  await click("Ligar segundo fator")
  expect(screen.queryByLabelText("Código do aplicativo")).toBeNull()
  await userEvent.type(screen.getByLabelText("Sua senha"), "minha-senha{Enter}")
  expect(await screen.findByRole("img", { name: /QR code/ })).toBeTruthy()
  expect(api.startSecondFactor).toHaveBeenCalledWith("minha-senha", "")

  await userEvent.click(screen.getByRole("checkbox", { name: /tokens de API e desligar as minhas contas de chat/ }))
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
  renderWithQuery(<SecondFactorBlock access={{ tokens: false, chats: false }} />)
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
  renderWithQuery(<SecondFactorBlock access={{ tokens: false, chats: false }} />)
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
  renderWithQuery(<SecondFactorBlock access={{ tokens: false, chats: false }} />)
  expect(await screen.findByText(/Você não tem mais códigos/)).toBeTruthy()
  await click("Desligar")
  await userEvent.type(screen.getByLabelText("Sua senha"), "s")
  await userEvent.type(screen.getByLabelText("Código do aplicativo"), "123456{Enter}")
  await waitFor(() => expect(api.disableSecondFactor).toHaveBeenCalledWith("s", "123456"))
  expect(toast.success).toHaveBeenCalledWith("Segundo fator desligado")
})

it("não oferece desligar quando a organização exige", async () => {
  api.getSecondFactor.mockResolvedValue({ ...on, required: true })
  renderWithQuery(<SecondFactorBlock access={{ tokens: false, chats: false }} />)
  expect(await screen.findByText(/A organização o exige/)).toBeTruthy()
  expect(screen.queryByRole("button", { name: "Desligar" })).toBeNull()
  expect(screen.getByRole("button", { name: "Trocar de aplicativo" })).toBeTruthy()
})

it("avisa quando não consegue ler, e tenta de novo", async () => {
  api.getSecondFactor.mockRejectedValueOnce(new Error("fora do ar"))
  renderWithQuery(<SecondFactorBlock access={{ tokens: false, chats: false }} />)
  expect(await screen.findByText("fora do ar")).toBeTruthy()
  await click("Tentar de novo")
  expect(await screen.findByText("Desligado")).toBeTruthy()
})

it("ligar e trocar dizem antes o que deixa de valer", async () => {
  const view = renderWithQuery(<SecondFactorBlock access={{ tokens: false, chats: false }} />)
  await click("Ligar segundo fator")
  expect(screen.getByText(/Os outros navegadores em que você entrou serão desconectados/)).toBeTruthy()
  expect(screen.queryByText(/códigos de recuperação que você tem hoje/)).toBeNull()
  view.unmount()
  api.getSecondFactor.mockResolvedValue(on)
  renderWithQuery(<SecondFactorBlock access={{ tokens: false, chats: false }} />)
  expect(await screen.findByText("Restam 9 códigos de recuperação. Não guardou? Gere outros.")).toBeTruthy()
  await click("Trocar de aplicativo")
  expect(
    screen.getByText(/serão desconectados quando a troca terminar, e os códigos de recuperação.*deixam de valer/)
  ).toBeTruthy()
})

it("trocar de tipo de código limpa o erro do outro, e cada um tem a sua mensagem", async () => {
  api.getSecondFactor.mockResolvedValue(on)
  api.disableSecondFactor.mockRejectedValue(new ApiError(422, "wrong_code", "código incorreto"))
  renderWithQuery(<SecondFactorBlock access={{ tokens: false, chats: false }} />)
  await click("Desligar")
  await userEvent.type(screen.getByLabelText("Sua senha"), "s")
  await userEvent.type(screen.getByLabelText("Código do aplicativo"), "123456{Enter}")
  expect(await screen.findByText(/confira se a hora do celular está no automático/)).toBeTruthy()
  await click("Perdi o celular: usar um código de recuperação")
  expect(screen.queryByText(/hora do celular/)).toBeNull()
  const field = screen.getByLabelText("Código de recuperação")
  expect(field).not.toBeInvalid()
  await userEvent.type(field, "aaaa-bbbb-cccc-dddd{Enter}")
  expect(await screen.findByText(/^Código de recuperação incorreto ou já usado/)).toBeTruthy()
})

it("o limite de tentativas, que também é da senha, não culpa o código", async () => {
  api.getSecondFactor.mockResolvedValue(on)
  api.disableSecondFactor.mockRejectedValue(new ApiError(429, "too_many_attempts", "muitas tentativas"))
  renderWithQuery(<SecondFactorBlock access={{ tokens: false, chats: false }} />)
  await click("Desligar")
  await userEvent.type(screen.getByLabelText("Sua senha"), "s")
  await userEvent.type(screen.getByLabelText("Código do aplicativo"), "123456{Enter}")
  expect(await screen.findByText("muitas tentativas")).toBeTruthy()
  expect(screen.getByLabelText("Código do aplicativo")).not.toBeInvalid()
})

it("quem recomeça a ligar apaga a chave anterior do aplicativo", async () => {
  renderWithQuery(<SecondFactorBlock access={{ tokens: false, chats: false }} />)
  const begin = async () => {
    await click("Ligar segundo fator")
    await userEvent.type(screen.getByLabelText("Sua senha"), "s{Enter}")
    await screen.findByRole("img", { name: /QR code/ })
  }
  await begin()
  expect(screen.queryByText(/Esta é uma chave nova/)).toBeNull()
  await click("Cancelar")
  await begin()
  expect(screen.getByText(/Esta é uma chave nova.*apague-a dele/)).toBeTruthy()
})

it("os códigos de recuperação não ficam na memória depois de guardados", async () => {
  const { client } = renderWithQuery(<SecondFactorBlock access={{ tokens: false, chats: false }} />)
  await click("Ligar segundo fator")
  await userEvent.type(screen.getByLabelText("Sua senha"), "s{Enter}")
  await userEvent.type(await screen.findByLabelText("Código do aplicativo"), "123456{Enter}")
  await click("Já guardei")
  const kept = () =>
    JSON.stringify(
      client
        .getMutationCache()
        .getAll()
        .map((m) => m.state.data ?? null)
    )
  await waitFor(() => expect(kept()).not.toContain("aaaa-1111"))
})
