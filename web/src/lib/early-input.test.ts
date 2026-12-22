import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { createEarlyInput, EARLY_INPUT_MAX_AGE_MS, EARLY_INPUT_MAX_LENGTH } from "./early-input"
import { ENTER_DELAY_MS } from "./terminal-protocol"

beforeEach(() => void vi.useFakeTimers())
afterEach(() => void vi.useRealTimers())

function setup() {
  const sent: string[] = []
  const onDiscard = vi.fn()
  return { sent, onDiscard, input: createEarlyInput((data) => sent.push(data), onDiscard) }
}

describe("createEarlyInput", () => {
  it("envia na ordem, com o Enter separado do texto, e o que chega no meio espera a vez", () => {
    const { sent, input } = setup()
    for (const key of ["o", "i", "\r", "\r", "x"]) {
      expect(input.add(key)).toBe(true)
    }
    expect(sent).toEqual([])

    input.release()
    expect(sent).toEqual(["o", "i"])
    input.add("y")
    input.release()
    vi.advanceTimersByTime(ENTER_DELAY_MS)
    expect(sent).toEqual(["o", "i", "\r", "\r"])
    vi.advanceTimersByTime(ENTER_DELAY_MS)
    expect(sent).toEqual(["o", "i", "\r", "\r", "x", "y"])

    // Aberto, repassa na hora, inclusive uma colagem de várias linhas.
    input.add("a\rb")
    expect(sent.at(-1)).toBe("a\rb")
  })

  it("passado o prazo da primeira tecla, joga tudo fora e volta a aceitar ao abrir", () => {
    const { sent, onDiscard, input } = setup()
    vi.advanceTimersByTime(EARLY_INPUT_MAX_AGE_MS * 2)
    input.add("s")
    vi.advanceTimersByTime(EARLY_INPUT_MAX_AGE_MS - 1)
    input.add("\r")
    expect(onDiscard).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    expect(onDiscard).toHaveBeenCalledOnce()
    expect(input.add("\r")).toBe(false)

    input.release()
    expect(sent).toEqual([])
    input.add("n")
    expect(sent).toEqual(["n"])
  })

  it("não envia tecla velha quando o computador dormiu e o temporizador não correu", () => {
    const { sent, input } = setup()
    input.add("\r")
    vi.setSystemTime(Date.now() + EARLY_INPUT_MAX_AGE_MS + 1)
    input.release()
    expect(sent).toEqual([])
  })

  it("acima do limite, não envia um pedaço", () => {
    const { sent, onDiscard, input } = setup()
    expect(input.add("a".repeat(EARLY_INPUT_MAX_LENGTH))).toBe(true)
    expect(input.add("b")).toBe(false)
    expect(onDiscard).toHaveBeenCalledOnce()
    input.release()
    expect(sent).toEqual([])
  })

  it("recusa colagem de várias linhas, que viraria vários Enters, mas guarda Alt+Enter", () => {
    const { sent, onDiscard, input } = setup()
    expect(input.add("\x1b\r")).toBe(true)
    expect(input.add("rm a\rrm b")).toBe(false)
    expect(onDiscard).toHaveBeenCalledOnce()
    input.release()
    expect(sent).toEqual([])
  })

  it("descartado no meio do envio, para", () => {
    const { sent, onDiscard, input } = setup()
    input.add("s")
    input.add("\r")
    input.release()
    input.discard()
    vi.runAllTimers()
    expect(sent).toEqual(["s"])
    expect(onDiscard).not.toHaveBeenCalled()
  })
})
