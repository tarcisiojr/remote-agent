import { expect, it } from "vitest"

import { clockText, effectiveRecording, sizeText } from "./recordings"

it("de fábrica, não grava", () => {
  expect(effectiveRecording()).toEqual({
    enabled: { value: false, origin: "installation" },
    keepDays: { value: 30, origin: "installation" },
    sessionMB: { value: 20, origin: "installation" },
    personMB: { value: 200, origin: "installation" },
  })
})

it("o time só desliga e diminui", () => {
  const org = { enabled: true, keepDays: 60 }
  const strict = effectiveRecording(org, { enabled: false, keepDays: 7, sessionMB: 50 })
  expect(strict.enabled).toEqual({ value: false, origin: "team" })
  expect(strict.keepDays).toEqual({ value: 7, origin: "team" })
  expect(strict.sessionMB).toEqual({ value: 20, origin: "installation" })
  expect(effectiveRecording({}, { enabled: true }).enabled.value).toBe(false)
  expect(effectiveRecording(org, { keepDays: 90 }).keepDays).toEqual({ value: 60, origin: "organization" })
})

it("escreve o tempo e o tamanho", () => {
  expect([0, 65.9, 3725, -3].map(clockText)).toEqual(["0:00", "1:05", "1:02:05", "0:00"])
  expect([10, 2048, 1.5 * 1024 * 1024].map(sizeText)).toEqual(["1 KB", "2 KB", "1,5 MB"])
})
