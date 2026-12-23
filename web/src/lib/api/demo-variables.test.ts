import { expect, it } from "vitest"

import { demoVariables } from "./demo-variables"

const make = (on = true) =>
  demoVariables({
    now: () => 0,
    enabled: () => ({ value: on, origin: on ? "installation" : "organization" }),
    sandbox: () => ({ teamId: "team-pagamentos", repoUrl: "https://gitlab.com/empresa/api.git" }),
  })

it("segue a precedência do servidor", async () => {
  const api = make()
  const { items } = await api.getSandboxVariables("sbx")
  expect(items.map((v) => [v.name, v.from.scope, v.over.map((o) => o.scope)])).toEqual([
    ["DATABASE_URL", "own_repo", []],
    ["NPM_TOKEN", "own", ["team"]],
    ["SENTRY_DSN", "team_repo", ["team"]],
  ])
  const off = await make(false).getSandboxVariables("sbx")
  expect(off).toMatchObject({ teamOff: true, items: [{ name: "DATABASE_URL" }, { name: "NPM_TOKEN", over: [] }] })
})

it("guarda, troca e apaga as da pessoa e as do time", async () => {
  const api = make()
  const saved = await api.putVariable({ name: "A", value: "x", repo: "https://GitLab.com/empresa/site.git" })
  expect(saved.repo).toBe("gitlab.com/empresa/site")
  expect((await api.putVariable({ name: "A", value: "y", repo: "gitlab.com/empresa/site" })).id).toBe(saved.id)
  await api.deleteVariable(saved.id)
  await expect(api.deleteVariable(saved.id)).rejects.toMatchObject({ status: 404 })
  await expect(api.putVariable({ name: "A", value: "x", repo: "gitlab.com/empresa" })).rejects.toMatchObject({
    status: 422,
  })

  const bot = await api.putTeamVariable("outro", { name: "B", value: "x" })
  expect((await api.listTeamVariables("outro")).items).toEqual([bot])
  await api.deleteTeamVariable("outro", bot.id)
  for (let i = 0; i < 50; i++) await api.putTeamVariable("outro", { name: `V${i}`, value: "x" })
  await expect(api.putTeamVariable("outro", { name: "MAIS", value: "x" })).rejects.toMatchObject({ status: 409 })
  await expect(make(false).putTeamVariable("outro", { name: "B", value: "x" })).rejects.toMatchObject({ status: 409 })
})

it("na sandbox de uma tarefa, só chegam as escolhidas e as liberadas", async () => {
  let open = true
  const taskVariables = { choice: { mode: "none" as const }, freed: [] as string[] }
  const api = demoVariables({
    now: () => 0,
    enabled: () => ({ value: true, origin: "installation" }),
    tasks: () => open,
    sandbox: () => ({ repoUrl: "https://gitlab.com/empresa/api.git", taskVariables }),
  })
  expect(await api.getSandboxVariables("sbx")).toMatchObject({
    items: [],
    task: { held: ["DATABASE_URL", "NPM_TOKEN"] },
  })
  await api.freeSandboxVariable("sbx", "NPM_TOKEN")
  expect(await api.getSandboxVariables("sbx")).toMatchObject({
    items: [{ name: "NPM_TOKEN" }],
    task: { freed: ["NPM_TOKEN"] },
  })
  open = false
  expect(await api.getSandboxVariables("sbx")).toMatchObject({ items: [], task: { off: true } })
  await api.holdSandboxVariable("sbx", "NPM_TOKEN")
  expect(taskVariables.freed).toEqual([])
  await expect(make().freeSandboxVariable("sbx", "A")).rejects.toMatchObject({ status: 409 })
})
