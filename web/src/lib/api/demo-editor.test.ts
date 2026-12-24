import { expect, it } from "vitest"

import { demoEditor } from "./demo-editor"

it("na demonstração, o código liga uma máquina, que acaba no prazo ou quando a pessoa encerra", async () => {
  let at = Date.parse("2026-12-20T12:00:00Z")
  let on = true
  const api = demoEditor({
    now: () => at,
    rules: () => ({
      editor: { value: on, origin: "organization" },
      editorSeconds: { value: 3600, origin: "installation" },
    }),
  })
  const accesses = async () => (await api.getSandboxEditors("sbx")).accesses
  await api.createEditorCode("sbx")
  expect(await accesses()).toEqual([])
  at += 12_000
  const [first] = await accesses()
  expect(first).toMatchObject({ device: "darwin/arm64", connections: 1 })
  await api.endEditor("sbx", first.id)
  expect(await accesses()).toEqual([])

  await api.createEditorCode("sbx")
  at += 12_000
  expect(await accesses()).toHaveLength(1)
  at += 3_600_000
  expect(await accesses()).toEqual([])
  expect(await api.listEditorDownloads()).toHaveLength(4)
  on = false
  await expect(api.createEditorCode("sbx")).rejects.toThrow("não deixa")
})
