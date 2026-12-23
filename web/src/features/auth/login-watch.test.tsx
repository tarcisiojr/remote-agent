import { act, screen } from "@testing-library/react"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { renderWithQuery } from "@/test/render"
import { LoginWatch } from "./login-watch"

const { api, toast } = vi.hoisted(() => ({
  api: { getLoginTime: vi.fn(), touchLogin: vi.fn() },
  toast: { warning: vi.fn(), dismiss: vi.fn() },
}))
vi.mock("@/lib/api", async (importOriginal) => ({ ...(await importOriginal<object>()), api }))
vi.mock("sonner", () => ({ toast }))

const MINUTE = 60_000
/** Até quando o servidor deixa: cada consulta diz quanto falta. */
let endsAt: number
let idleAt: number | undefined
let idleSeconds: number

beforeEach(() => {
  vi.useFakeTimers()
  vi.clearAllMocks()
  vi.setSystemTime(new Date(2026, 11, 23, 10, 0))
  endsAt = Date.now() + 720 * MINUTE
  idleAt = undefined
  idleSeconds = 0
  const time = () => ({
    endsIn: (endsAt - Date.now()) / 1000,
    idleSeconds,
    ...(idleAt !== undefined && { idleIn: (idleAt - Date.now()) / 1000 }),
  })
  api.getLoginTime.mockImplementation(async () => time())
  api.touchLogin.mockImplementation(async () => {
    if (idleSeconds) idleAt = Date.now() + idleSeconds * 1000
    return time()
  })
})
afterEach(() => vi.useRealTimers())

const wait = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms))
const press = () => window.dispatchEvent(new KeyboardEvent("keydown", { key: "a" }))
const open = async () => {
  const onEnterAgain = vi.fn()
  const view = renderWithQuery(<LoginWatch entering={false} onEnterAgain={onEnterAgain} />)
  await wait(0)
  return { onEnterAgain, ...view }
}
const limitIdle = (seconds: number) => {
  idleSeconds = seconds
  idleAt = Date.now() + seconds * 1000
}

it("consultar o prazo não conta como uso", async () => {
  await open()
  await wait(60 * MINUTE)
  expect(api.getLoginTime.mock.calls.length).toBeGreaterThan(5)
  expect(api.touchLogin).not.toHaveBeenCalled()
})

it("conta o uso uma vez por minuto, com o último do minuto", async () => {
  await open()
  press()
  press()
  expect(api.touchLogin).toHaveBeenCalledTimes(1)
  await wait(59_000)
  press()
  expect(api.touchLogin).toHaveBeenCalledTimes(1)
  await wait(1000)
  expect(api.touchLogin).toHaveBeenCalledTimes(2)
  await wait(10 * MINUTE)
  expect(api.touchLogin).toHaveBeenCalledTimes(2)
})

it("para de contar quando sai da tela", async () => {
  const { unmount } = await open()
  press()
  press()
  unmount()
  press()
  await wait(5 * MINUTE)
  expect(api.touchLogin).toHaveBeenCalledTimes(1)
})

it("avisa cinco minutos antes do fim, uma vez, e leva a entrar de novo", async () => {
  const { onEnterAgain } = await open()
  await wait(714 * MINUTE)
  expect(toast.warning).not.toHaveBeenCalled()
  await wait(2 * MINUTE)
  expect(toast.warning).toHaveBeenCalledTimes(1)
  const [title, options] = toast.warning.mock.calls[0]
  expect(title).toBe("Seu login acaba às 22:00")
  expect(options.description).toMatch(/O que você estiver escrevendo aqui se perde/)
  options.action.onClick()
  expect(onEnterAgain).toHaveBeenCalledOnce()
  // Quem fechou o aviso não o vê de novo a cada consulta.
  press()
  await wait(3 * MINUTE)
  expect(toast.warning).toHaveBeenCalledTimes(1)
})

it("sem uso, avisa antes e Continuar renova na hora", async () => {
  limitIdle(15 * 60)
  await open()
  press()
  await wait(11 * MINUTE)
  expect(toast.warning).toHaveBeenCalledTimes(1)
  const [title, options] = toast.warning.mock.calls[0]
  expect(title).toBe("Sem uso, seu login acaba às 10:15")
  expect(options.description).toMatch(/O que você estiver escrevendo aqui se perde/)
  toast.dismiss.mockClear()
  options.action.onClick()
  await wait(0)
  expect(api.touchLogin).toHaveBeenCalledTimes(2)
  expect(toast.dismiss).toHaveBeenCalledWith("login-end")
  // O próximo período avisa de novo.
  await wait(11 * MINUTE)
  expect(toast.warning).toHaveBeenCalledTimes(2)
})

it("ao sair da tela leva o aviso que mostrou, e nunca dispensa um que não mostrou", async () => {
  const quiet = await open()
  await wait(60 * MINUTE)
  quiet.unmount()
  expect(toast.dismiss).not.toHaveBeenCalled()
  endsAt = Date.now() + 4 * MINUTE
  const { unmount } = await open()
  expect(toast.warning).toHaveBeenCalledTimes(1)
  unmount()
  expect(toast.dismiss).toHaveBeenCalledWith("login-end")
})

it("não avisa se a pessoa usou a plataforma em outra aba", async () => {
  limitIdle(3600)
  await open()
  await wait(54 * MINUTE)
  idleAt = Date.now() + 60 * MINUTE
  await wait(5 * MINUTE)
  expect(toast.warning).not.toHaveBeenCalled()
})

it("um prazo diminuído pela organização aparece na consulta seguinte", async () => {
  await open()
  endsAt = Date.now() + 9 * MINUTE
  await wait(5 * MINUTE + 1000)
  expect(toast.warning).toHaveBeenCalledTimes(1)
})

it("um prazo de um mês não estoura o relógio do navegador", async () => {
  endsAt = Date.now() + 30 * 24 * 60 * MINUTE
  await open()
  await wait(1000)
  expect(api.getLoginTime).toHaveBeenCalledTimes(1)
  expect(toast.warning).not.toHaveBeenCalled()
})

it("passado o fim, confere com o servidor até ele responder", async () => {
  endsAt = Date.now() + 1000
  await open()
  api.getLoginTime.mockRejectedValue(new Error("rede"))
  const before = api.getLoginTime.mock.calls.length
  await wait(25_000)
  expect(api.getLoginTime.mock.calls.length).toBeGreaterThan(before + 1)
  expect(screen.queryByRole("alert")).toBeNull()
})

it("um uso que não chega ao servidor faz conferir o prazo", async () => {
  await open()
  api.touchLogin.mockRejectedValue(new Error("rede"))
  press()
  await wait(0)
  expect(api.getLoginTime).toHaveBeenCalledTimes(2)
})
