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
    await expect(api.getTeamProfilePolicy(TEAM)).resolves.toEqual({ personalSkills: true, commands: true })
    await api.setTeamProfilePolicy(TEAM, { personalSkills: false, commands: true })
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
