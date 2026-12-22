import { docker, logsOf } from "../support/docker.ts"
import { platform } from "../support/platform.ts"
import { expect, test } from "../support/test.ts"
import { expectConnected, openSession, sandboxAction, sandboxHeading } from "../support/ui.ts"

/** Onde cada agente procura as skills da plataforma. */
const SKILLS = ["/etc/claude-code/.claude/skills", "/etc/remote-agents/skills"]
const INSTRUCTIONS = "/etc/claude-code/CLAUDE.md"
const HANDMADE = "/home/dev/.claude/skills/feita-a-mao/SKILL.md"

const skill = (name: string, text: string) => `---\nname: ${name}\ndescription: Use ao testar ${name}.\n---\n\n${text}\n`

test("a skill do time e a pessoal chegam à sandbox, e a que sai do time some", async ({ app, admin, person, newPerson }) => {
  const team = await admin.send<{ id: string }>("POST", "/api/v1/teams", { name: `Perfis ${person.email.slice(4, 12)}` })
  await admin.send("POST", `/api/v1/teams/${team.id}/members`, { email: person.email, role: "member" })
  const shared = await admin.send<{ id: string }>("POST", `/api/v1/profiles/${team.id}/skills`, {
    files: { "SKILL.md": skill("publicar", "Passo do time."), "referencias/rotas.md": "rotas do time" },
  })
  await admin.send("PUT", `/api/v1/profiles/${team.id}/instructions`, { text: "Escreva em português.", version: 0 })

  await test.step("a pessoa cria a skill dela e confere o que o agente vai receber", async () => {
    await app.reload() // Ela entrou no time com a página já aberta.
    await app.getByRole("button", { name: "Configurações" }).click()
    await app.getByRole("button", { name: "Perfis e skills" }).click()
    await app.getByRole("button", { name: "Nova skill" }).click()
    await app.getByRole("textbox", { name: "Conteúdo de SKILL.md" }).fill(skill("minha", "Passo pessoal."))
    await app.getByRole("button", { name: "Salvar skill" }).click()
    await app.getByRole("combobox", { name: "Time da sandbox" }).click()
    await app.getByRole("option", { name: /^Perfis/ }).click()
    const parts = app.getByRole("list", { name: "Partes do perfil" })
    await expect(parts.getByRole("listitem")).toHaveText([/Instruções/, /publicar.*vai para o agente/, /minha.*vai para o agente/])
  })

  const { id } = await person.api.send<{ id: string }>("POST", "/api/v1/sandboxes", {
    blueprint: "linux-claude",
    title: "Com perfil",
    teamId: team.id,
  })
  await expectConnected(app, "Com perfil")
  /** Roda na sandbox; o container muda quando ela é retomada. */
  const inside = async (...command: string[]) => {
    const container = (await docker("ps", "-q", "--filter", `label=remote-agents.sandbox=${id}`)).trim()
    return docker("exec", container, ...command)
  }
  const names = async (dir: string) => (await inside("ls", "-A", dir)).split("\n").filter(Boolean)

  await test.step("cada agente acha as skills e as instruções onde procura", async () => {
    for (const dir of SKILLS) {
      expect(await names(dir)).toEqual(["minha", "publicar"])
      expect(await inside("cat", `${dir}/publicar/referencias/rotas.md`)).toBe("rotas do time")
    }
    const text = await inside("cat", INSTRUCTIONS)
    expect(text).toMatch(/### Perfil do time Perfis .*\n\nEscreva em português\./)
    expect(await inside("cat", "/home/dev/.config/opencode/opencode.json")).toContain(SKILLS[1])
    const terminal = await openSession(app, "Com perfil", "conversa")
    await terminal.type(`ler ${SKILLS[1]}/minha/SKILL.md`)
    await terminal.expectText("Passo pessoal.")
  })
  // Uma skill que a pessoa pôs na sandbox à mão não é da plataforma.
  await inside("sh", "-c", `mkdir -p $(dirname ${HANDMADE}) && echo minha > ${HANDMADE}`)

  await test.step("a mudança espera a pessoa aplicar", async () => {
    await person.api.send("PUT", "/api/v1/profiles/me/instructions", { text: "Prefiro respostas curtas.", version: 0 })
    await app.reload()
    await app.getByRole("button", { name: "Há perfil novo", exact: true }).click()
    expect(await inside("cat", INSTRUCTIONS)).not.toContain("respostas curtas")
    await app.getByRole("button", { name: "Aplicar perfil novo" }).click()
    await expect(app.getByText("Perfil aplicado").first()).toBeVisible()
    await expect(app.getByRole("button", { name: "Há perfil novo", exact: true })).toHaveCount(0)
    expect(await inside("cat", INSTRUCTIONS)).toContain("Prefiro respostas curtas.")
    await app.keyboard.press("Escape")
    await expect(app.getByRole("dialog", { name: "Vínculos e atividade da sessão" })).toHaveCount(0)
  })

  await test.step("tirada do time, a skill some ao retomar, e a feita à mão fica", async () => {
    await admin.send("DELETE", `/api/v1/profile-items/${shared.id}`)
    await sandboxAction(app, "Com perfil", "Suspender")
    await expect(sandboxHeading(app, "Com perfil")).toHaveText(/suspensa$/, { timeout: 60_000 })
    await sandboxAction(app, "Com perfil", "Retomar")
    await expectConnected(app, "Com perfil")
    for (const dir of SKILLS) await expect.poll(() => names(dir)).toEqual(["minha"])
    expect(await inside("cat", HANDMADE)).toBe("minha\n")
  })

  await test.step("o perfil pessoal é só da pessoa, e o conteúdo não sai nos registros", async () => {
    const boss = await newPerson("Gil", "admin")
    const mine = await person.api.send<{ skills: { id: string }[] }>("GET", "/api/v1/profiles/me")
    expect((await boss.api.fetch("GET", `/api/v1/profile-items/${mine.skills[0].id}`)).status()).toBe(404)
    expect((await boss.api.fetch("GET", `/api/v1/sandboxes/${id}/profile`)).status()).toBe(404)
    for (const service of ["controlplane", "relay"]) {
      expect(await logsOf(`${platform.run}-${service}-1`)).not.toMatch(/Passo pessoal|respostas curtas/)
    }
    expect(JSON.stringify(await admin.send("GET", "/api/v1/audit?_limit=100"))).not.toMatch(/Passo pessoal|respostas curtas/)
  })
})
