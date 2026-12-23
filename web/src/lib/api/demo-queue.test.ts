import { expect, it } from "vitest"

import { demoQueue } from "./demo-queue"

it("cancela e confirma como a plataforma", async () => {
  const api = demoQueue(() => Date.parse("2026-12-10T12:00:00Z"))
  const ids = async () => (await api.listQueue()).map((i) => i.id)
  expect(await ids()).toHaveLength(5)
  await api.confirmTask("tsk-fila97")
  await api.cancelTask("tsk-fila131")
  expect(await ids()).toEqual(["tsk-fila31", "tsk-fila34", "rev-fila1"])
  await expect(api.cancelTask("tsk-fila131")).rejects.toMatchObject({ status: 409 })
  expect(await api.confirmQueue("trg-loja")).toEqual({ count: 0 })
  expect(await api.cancelQueue("trg-loja")).toEqual({ count: 2 })
  expect(await ids()).toEqual(["rev-fila1"])
})
