import { afterEach, expect, it, vi } from "vitest"

import { KEEP_OPEN, keepOpen } from "./keep-open"

afterEach(() => document.body.replaceChildren())

const close = (reason: string, target: Element = document.body) => {
  const [change, cancel] = [vi.fn(), vi.fn()]
  const event = new Event("x")
  Object.defineProperty(event, "target", { value: target })
  keepOpen(change)(false, { reason, event, cancel })
  return { closed: change.mock.calls.length === 1, canceled: cancel.mock.calls.length === 1 }
}

it("com o login por cima, só o próprio formulário se fecha", () => {
  expect(close("escape-key")).toEqual({ closed: true, canceled: false })
  document.body.innerHTML = `<div ${KEEP_OPEN}></div>`
  for (const reason of ["escape-key", "focus-out", "outside-press"]) {
    expect(close(reason)).toEqual({ closed: false, canceled: true })
  }
  expect(close("close-press")).toEqual({ closed: true, canceled: false })
})

it("clicar num aviso não fecha o formulário", () => {
  document.body.innerHTML = `<ol data-sonner-toaster><button></button></ol>`
  expect(close("outside-press", document.querySelector("button")!)).toEqual({ closed: false, canceled: true })
  expect(close("outside-press")).toEqual({ closed: true, canceled: false })
})
