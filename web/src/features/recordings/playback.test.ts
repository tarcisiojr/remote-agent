import { expect, it, vi } from "vitest"

import type { Cast } from "@/lib/cast"
import { Playback, type PlaybackState } from "./playback"

const cast: Cast = {
  cols: 80,
  rows: 24,
  events: [
    { at: 0, output: "a" },
    { at: 1, output: "b" },
    { at: 1, size: { cols: 100, rows: 30 } },
    { at: 1, output: "c" },
    { at: 11, output: "d" },
  ],
}

/** Uma tela que guarda o que recebeu, e o último estado anunciado. */
function player() {
  const calls: string[] = []
  const last: { state?: PlaybackState } = {}
  const screen = {
    reset: () => void calls.push("reset"),
    resize: (cols: number, rows: number) => void calls.push(`${cols}x${rows}`),
    write: (data: string, done: () => void) => {
      calls.push(data)
      done()
    },
  }
  const playback = new Playback(cast, screen, (state) => (last.state = state))
  const settle = () => vi.waitFor(() => expect(last.state?.seeking).toBe(false))
  return { playback, calls, last, settle }
}

it("toca no tempo, na velocidade escolhida, e para no fim", async () => {
  const { playback, calls, last, settle } = player()
  await settle()
  expect(calls).toEqual(["80x24", "a"])
  playback.play()
  await settle()
  playback.tick(1000)
  playback.tick(1500)
  await settle()
  expect(last.state).toMatchObject({ playing: true, position: 0.5 })
  expect(calls).toEqual(["80x24", "a"])
  playback.speed = 2
  playback.tick(1750)
  await settle()
  // O tamanho muda entre o que veio antes e o que veio depois dele.
  expect(calls).toEqual(["80x24", "a", "b", "100x30", "c"])
  playback.tick(9000)
  await settle()
  expect(calls.at(-1)).toBe("d")
  expect(last.state).toMatchObject({ playing: false, position: 2, duration: 2 })
})

it("volta redesenhando do começo, e do fim toca de novo", async () => {
  const { playback, calls, last, settle } = player()
  playback.seek(99)
  await settle()
  expect(last.state?.position).toBe(2)
  calls.length = 0
  playback.seek(0.5)
  await settle()
  expect(calls).toEqual(["reset", "80x24", "a"])
  playback.seek(2)
  await settle()
  playback.play()
  await settle()
  expect(last.state).toMatchObject({ playing: true, position: 0 })
  playback.pause()
  expect(last.state?.playing).toBe(false)
})

it("mostrar o tempo parado não muda o ponto em que se está", async () => {
  const { playback, calls, last, settle } = player()
  playback.seek(2)
  await settle()
  const drawn = calls.length
  playback.setSkipIdle(false)
  expect(last.state).toMatchObject({ position: 11, duration: 11 })
  playback.setSkipIdle(true)
  expect(last.state).toMatchObject({ position: 2, duration: 2 })
  expect(calls).toHaveLength(drawn)
})

it("fechada, não desenha mais", async () => {
  const { playback, calls, settle } = player()
  await settle()
  playback.close()
  playback.seek(2)
  playback.tick(1)
  await Promise.resolve()
  expect(calls).toEqual(["80x24", "a"])
})
