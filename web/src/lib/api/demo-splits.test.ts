import { expect, it } from "vitest"

import { demoSplits } from "./demo-splits"

const req = { title: "Nova", parts: ["a", "b", "c"].map((title) => ({ title, text: title })) }

it("a demonstração confirma, refaz, dispensa e cancela", async () => {
  const api = demoSplits(() => 1_800_000_000_000)
  const [proposed] = await api.listSplits()
  expect(proposed.state).toBe("proposed")
  expect(proposed.base).toBe("main")
  const started = await api.confirmSplit(proposed.id, req)
  expect(started.parts.map((p) => p.state)).toEqual(["starting", "starting", "waiting"])

  expect(started.base).toBeUndefined() // a pessoa apagou o branch da proposta

  await api.movePart(proposed.id, "p1", "retry")
  await api.movePart(proposed.id, "p2", "skip")
  await api.movePart(proposed.id, "p3", "finish")
  const moved = await api.getSplit(proposed.id)
  expect(moved.parts.map((p) => [p.state, p.attempt])).toEqual([
    ["waiting", 2],
    ["skipped", 1],
    ["done", 1],
  ])
  await expect(api.movePart(proposed.id, "p9", "skip")).rejects.toMatchObject({ status: 404 })

  await api.continueSplit(proposed.id)
  expect((await api.separateSplit(proposed.id)).separate).toBe(true)
  await api.cancelSplit(proposed.id)
  expect((await api.getSplit(proposed.id)).parts[0].state).toBe("canceled")
  await api.deleteSplit(proposed.id)
  await expect(api.getSplit(proposed.id)).rejects.toMatchObject({ status: 404 })

  expect(await api.splitRoom(2, false)).toMatchObject({ need: 3, missing: 0 })
  expect((await api.splitRoom(12, true)).missing).toBeGreaterThan(0)

  const made = await api.createSplit({ ...req, repoUrl: "https://git.example.com/acme/api.git" })
  expect((await api.listSplits())[0].id).toBe(made.id)
})
