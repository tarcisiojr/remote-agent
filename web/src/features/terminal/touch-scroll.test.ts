import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { attachTouchScroll } from "./touch-scroll"

function touch(type: string, ys: number[], time: number): Event {
  const event = new Event(type, { bubbles: true, cancelable: true })
  Object.defineProperty(event, "touches", { value: ys.map((y) => ({ clientX: 10, clientY: y })) })
  Object.defineProperty(event, "timeStamp", { value: time })
  return event
}

describe("attachTouchScroll", () => {
  let element: HTMLElement
  let detach: () => void
  let lines: number[]
  let frames: FrameRequestCallback[]
  const total = () => lines.reduce((sum, n) => sum + n, 0)
  const send = (type: string, ys: number[], time: number) => {
    const event = touch(type, ys, time)
    element.dispatchEvent(event)
    return event
  }

  beforeEach(() => {
    lines = []
    frames = []
    vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) => frames.push(cb))
    vi.stubGlobal("cancelAnimationFrame", () => (frames = []))
    vi.stubGlobal("matchMedia", () => ({ matches: false }))
    element = document.createElement("div")
    detach = attachTouchScroll(element, { rowHeight: () => 20, scroll: (n) => lines.push(n) })
  })
  afterEach(() => {
    detach()
    vi.unstubAllGlobals()
  })

  it("acompanha o dedo: arrastar para baixo mostra o que veio antes", () => {
    send("touchstart", [100], 0)
    const first = send("touchmove", [150], 50)
    send("touchmove", [165], 100)
    expect(total()).toBe(-3) // 65 px em linhas de 20 px
    expect(first.defaultPrevented).toBe(true) // senão a página recarrega
    send("touchmove", [100], 150)
    expect(total()).toBe(0)
  })

  it("não rola num toque simples nem com dois dedos", () => {
    send("touchstart", [100], 0)
    send("touchmove", [104], 20)
    send("touchend", [], 30)
    send("touchstart", [100, 200], 100)
    expect(send("touchmove", [10, 300], 120).defaultPrevented).toBe(false)
    expect(lines).toEqual([])
    expect(frames).toEqual([])
  })

  it("continua com embalo ao soltar e para no próximo toque", () => {
    send("touchstart", [300], 0)
    send("touchmove", [200], 50)
    send("touchend", [], 60)
    const dragged = total()
    const run = performance.now()
    for (let i = 1; i <= 5; i++) {
      frames.pop()?.(run + i * 16)
    }
    expect(total()).toBeGreaterThan(dragged)
    expect(frames).toHaveLength(1)
    send("touchstart", [200], 500)
    expect(frames).toEqual([])
  })

  it("não dá embalo quando o dedo para antes de soltar", () => {
    send("touchstart", [300], 0)
    send("touchmove", [200], 50)
    send("touchend", [], 400)
    expect(frames).toEqual([])
  })

  it("para de ouvir quando o terminal fecha", () => {
    detach()
    send("touchstart", [300], 0)
    send("touchmove", [200], 50)
    expect(lines).toEqual([])
  })
})
