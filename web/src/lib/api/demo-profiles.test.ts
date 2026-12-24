import { describe, expect, it } from "vitest"

import { SKILL_EXAMPLE } from "../profiles"
import { demoProfiles } from "./demo-profiles"

const TEAM = "team-pagamentos"
const make = () => demoProfiles(() => Date.parse("2026-12-20T12:00:00Z"))
const skill = (name: string) => ({ "SKILL.md": SKILL_EXAMPLE.replace("revisar-migracao", name) })

describe("perfis na demonstração", () => {
  it("grava, recusa versão velha, volta e apaga instruções", async () => {
    const api = make()
    await api.saveInstructions("me", "a", 0)
    await api.saveInstructions("me", "b", 1)
    await expect(api.saveInstructions("me", "c", 1)).rejects.toMatchObject({ status: 409 })
    const { instructions } = await api.getProfile("me")
    expect(instructions).toMatchObject({ version: 2, files: { "instructions.md": "b" } })
    await expect(api.restoreProfileItem(instructions!.id, 1)).resolves.toMatchObject({ version: 3 })
    expect((await api.listProfileVersions(instructions!.id)).map((v) => v.version)).toEqual([3, 2, 1])
    await expect(api.restoreProfileItem(instructions!.id, 9)).rejects.toMatchObject({ status: 404 })
    await api.saveInstructions("me", "", 3)
    expect((await api.getProfile("me")).instructions).toBeNull()
  })

  it("cria, importa, edita e apaga skills", async () => {
    const api = make()
    const made = await api.createSkill("me", skill("minha"))
    await expect(api.createSkill("me", skill("minha"))).rejects.toMatchObject({ status: 409 })
    await expect(api.createSkill("me", { "SKILL.md": "x" })).rejects.toMatchObject({ status: 422 })
    await expect(api.updateSkill(made.id, skill("outra"), 1)).resolves.toMatchObject({ name: "outra", version: 2 })
    await expect(api.updateSkill(made.id, skill("outra"), 1)).rejects.toMatchObject({ status: 409 })
    expect((await api.getProfileItem(made.id, 1)).name).toBe("minha")
    await expect(api.getProfileItem(made.id, 7)).rejects.toMatchObject({ status: 404 })
    await api.deleteProfileItem(made.id)
    await expect(api.getProfileItem(made.id)).rejects.toMatchObject({ status: 404 })
    expect(Object.keys(await api.importSkill("me", new File([""], "deploy.zip")))).toEqual(["SKILL.md"])
  })

  it("compõe com o motivo de cada skill que fica de fora", async () => {
    const api = make()
    const states = async () => (await api.previewProfile(TEAM, "")).skills.map((s) => `${s.level} ${s.name} ${s.state}`)
    expect(await states()).toEqual([
      "organization abrir-mr active",
      "team revisar-migracao active",
      "person abrir-mr hidden",
    ])
    const [team] = (await api.getProfile(TEAM)).skills
    await api.dismissSkill(team.id, true)
    expect((await api.getProfile(TEAM)).dismissed).toEqual([team.id])
    expect(await states()).toContain("team revisar-migracao dismissed")
    await api.dismissSkill(team.id, false)
    await api.setSkillState(team.id, { enabled: false, required: false })
    await expect(api.getTeamProfilePolicy(TEAM)).resolves.toEqual({
      personalSkills: true,
      commands: true,
      personalPlaybooks: true,
      personalMcp: true,
      mcpLogins: true,
    })
    await api.setTeamProfilePolicy(TEAM, {
      personalSkills: false,
      commands: true,
      personalPlaybooks: true,
      personalMcp: true,
      mcpLogins: true,
    })
    expect(await states()).toEqual([
      "organization abrir-mr active",
      "team revisar-migracao disabled",
      "person abrir-mr blocked",
    ])
    const [org] = (await api.getProfile("organization")).skills
    await expect(api.dismissSkill(org.id, true)).rejects.toMatchObject({ status: 409 })
    await api.setProfilePolicy({ ...(await api.getProfilePolicy()), personalSkills: false })
    expect((await api.getProfile("me")).policy.personalSkills).toBe(false)
  })

  it("avisa a sandbox de que há perfil novo e aplica", async () => {
    const api = make()
    await expect(api.getSandboxProfile("sbx-api")).resolves.toMatchObject({ applied: true, outdated: true })
    await expect(api.applySandboxProfile("sbx-api")).resolves.toMatchObject({ outdated: false })
    await expect(api.getSandboxProfile("sbx-web")).resolves.toMatchObject({ applied: false, outdated: false })
  })
})

describe("playbooks na demonstração", () => {
  const playbook = {
    name: "Meu",
    description: "",
    text: "Faça {{a}}",
    fields: [{ key: "a", label: "A", type: "text" as const, required: true }],
  }

  it("cria, edita, volta uma versão e monta o pedido", async () => {
    const api = make()
    const made = await api.createPlaybook("me", playbook)
    await expect(api.createPlaybook("me", playbook)).rejects.toMatchObject({ status: 409 })
    await expect(
      api.createPlaybook("me", { ...playbook, name: "X", text: "glpat-" + "0123456789abcdefghij" })
    ).rejects.toMatchObject({ status: 422 })
    await api.updatePlaybook(made.id, { ...playbook, text: "Refaça {{a}}" }, 1)
    await expect(api.updatePlaybook(made.id, playbook, 1)).rejects.toMatchObject({ status: 409 })
    const render = (version: number, values = {}) => api.renderPlaybook(made.id, { version, values, teamId: "" })
    await expect(render(1, { a: "isto" })).resolves.toBe("Faça isto")
    await expect(render(2, { a: "isto" })).resolves.toBe("Refaça isto")
    await expect(render(2)).rejects.toMatchObject({ status: 422 })
    await expect(render(9)).rejects.toMatchObject({ status: 404 })
    await api.restoreProfileItem(made.id, 1)
    api.countPlaybook(made.id)
    api.countPlaybook()
    expect((await api.getProfile("me")).playbooks).toMatchObject([{ name: "Meu", version: 3, uses: 1 }])
    expect((await api.getProfileItem(made.id)).playbook?.text).toBe("Faça {{a}}")
  })

  it("com os pessoais desligados, eles somem da escolha e não se cria outro", async () => {
    const api = make()
    await api.createPlaybook("me", (await api.listPlaybookExamples())[0])
    const levels = async () => (await api.listPlaybooks()).map((p) => p.level)
    expect(await levels()).toEqual(["person", "team", "organization"])
    await api.setProfilePolicy({ ...(await api.getProfilePolicy()), personalPlaybooks: false })
    expect(await levels()).toEqual(["team", "organization"])
    await expect(api.createPlaybook("me", playbook)).rejects.toMatchObject({ status: 422 })
  })
})
