import { renderHook } from "@testing-library/react"
import { afterEach, beforeEach, expect, it, vi } from "vitest"

import { useVisibleHeight } from "./use-touch"

const viewport = Object.assign(new EventTarget(), { height: 800, scale: 1 })
const appHeight = () => document.documentElement.style.getPropertyValue("--app-height")
const resize = (height: number) => {
  viewport.height = height
  viewport.dispatchEvent(new Event("resize"))
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.stubGlobal("visualViewport", viewport)
  vi.spyOn(window, "scrollTo").mockImplementation(() => {})
  Object.assign(viewport, { height: 800, scale: 1 })
  document.body.innerHTML = "<textarea></textarea>"
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

it("encolhe com o teclado e volta à altura inteira quando o campo perde o foco", () => {
  const { unmount } = renderHook(() => useVisibleHeight())
  const field = document.querySelector("textarea")!
  expect(appHeight()).toBe("")
  field.focus()
  resize(420)
  expect(appHeight()).toBe("420px")

  // O último aviso do iPad vem no meio da animação, e o campo já não tem o foco.
  field.blur()
  resize(735)
  expect(appHeight()).toBe("")

  field.focus()
  resize(420)
  unmount()
  expect(appHeight()).toBe("")
})

it("mede de novo quando a altura muda sem aviso", () => {
  renderHook(() => useVisibleHeight())
  document.querySelector("textarea")!.focus()
  resize(735)
  viewport.height = 800
  vi.advanceTimersByTime(1000)
  expect(appHeight()).toBe("800px")
})

it("não mexe na altura com a página ampliada", () => {
  renderHook(() => useVisibleHeight())
  document.querySelector("textarea")!.focus()
  viewport.scale = 2
  resize(300)
  expect(appHeight()).toBe("")
})
