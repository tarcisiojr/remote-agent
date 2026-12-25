import { expect, it } from "vitest"

import { demoWebEditor } from "./demo-web-editor"

it("na demonstração, o editor inicia, fica pronto e acaba pelo prazo, pela pessoa ou pela regra", async () => {
  let at = Date.parse("2026-12-20T12:00:00Z")
  let on = true
  const { api, open } = demoWebEditor({
    now: () => at,
    rules: () => ({
      webEditor: { value: on, origin: "team" },
      webEditorSeconds: { value: 3600, origin: "installation" },
      webEditorMemoryMb: { value: 2048, origin: "installation" },
    }),
  })
  const editor = async () => (await api.getWebEditor("sbx")).editor
  expect(await editor()).toBeUndefined()
  const first = await api.openWebEditor("sbx")
  expect(first.status).toBe("starting")
  expect((await api.openWebEditor("sbx")).id).toBe(first.id)
  at += 4_000
  expect(await editor()).toMatchObject({ status: "ready", expiresAt: "2026-12-20T13:00:00.000Z" })
  expect(open()).toBe(1)
  await api.endWebEditor("sbx")
  expect(await editor()).toMatchObject({ status: "ended", reason: "você o encerrou" })
  expect(open()).toBe(0)

  await api.openWebEditor("sbx")
  at += 3_600_000
  expect((await editor())?.reason).toBe("o prazo dele acabou")
  await api.openWebEditor("sbx")
  on = false
  expect((await editor())?.reason).toBe("o time não deixa abri-lo")
  await expect(api.openWebEditor("sbx")).rejects.toThrow("não deixa")
})
