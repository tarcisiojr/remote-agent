import { spawn } from "node:child_process"
import { randomUUID } from "node:crypto"
import { mkdtemp, rm, stat } from "node:fs/promises"
import { tmpdir } from "node:os"
import { join } from "node:path"

import { platform } from "../../support/platform.ts"
import { expect, test } from "../../support/test.ts"
import type { Api } from "../../support/api.ts"
import { openSession } from "../../support/ui.ts"

/** Muda as regras do editor na organização. */
async function editorRules(admin: Api, rules: { editor?: boolean; editorSeconds?: number }) {
  const { name, policy } = await admin.send<{ name: string; policy: { sandbox?: object } }>("GET", "/api/v1/organization")
  const { editor: _, editorSeconds: __, ...sandbox } = (policy.sandbox ?? {}) as Record<string, unknown>
  await admin.send("PUT", "/api/v1/organization", { name, policy: { ...policy, sandbox: { ...sandbox, ...rules } } })
}

/** A máquina da pessoa: uma pasta só deste teste faz o papel da HOME. */
class Machine {
  readonly home: string
  private constructor(home: string) {
    this.home = home
  }
  static async create() {
    return new Machine(await mkdtemp(join(tmpdir(), "ra-e2e-editor-")))
  }
  /** Começa um comando e devolve como ele termina. */
  start(command: string, args: string[], input = "") {
    const child = spawn(command, args, {
      env: { PATH: process.env.PATH, HOME: this.home, SSH_AUTH_SOCK: "/tmp/agente-da-pessoa" },
    })
    let out = ""
    for (const stream of [child.stdout, child.stderr]) stream.on("data", (chunk: Buffer) => (out += chunk.toString()))
    const ended = new Promise<{ code: number | null; out: string }>((done, fail) => {
      child.on("error", fail)
      child.on("close", (code) => done({ code, out }))
    })
    if (input) child.stdin.end(input)
    return { child, ended }
  }
  run(command: string, args: string[], input = "") {
    const { child, ended } = this.start(command, args, input)
    if (!input) child.stdin.end()
    return ended
  }
  /** O ssh lê a pasta da conta, e não a HOME: aqui ele recebe o arquivo que o programa escreveu. */
  ssh = (...args: string[]) => this.run("ssh", ["-F", join(this.home, ".ssh/config"), ...args])
}

test("a pessoa abre a sandbox no editor da máquina dela, por SSH, e corta o acesso", async ({
  app,
  person,
  admin,
  newPerson,
}) => {
  test.setTimeout(150_000)
  const title = `Editor ${randomUUID().slice(0, 6)}`
  const { id } = await person.createSandbox({ title })
  const path = `/api/v1/sandboxes/${id}/editor`
  const host = `ra-${id}`
  const machine = await Machine.create()
  const program = join(machine.home, ".local/bin/ra-editor")
  const button = app.getByRole("button", { name: /^Abrir no editor/ })
  const dialog = app.getByRole("dialog", { name: "Abrir no editor" })
  try {
    await test.step("vem desligado", async () => {
      await openSession(app, title, "editar")
      expect((await person.api.fetch("POST", path)).status()).toBe(403)
      await expect(button).toHaveCount(0)
    })

    await editorRules(admin, { editor: true })
    await app.reload()

    await test.step("instala o programa e liga a máquina com o que a tela diz", async () => {
      await button.click()
      const install = await dialog.getByText(/SHA|shasum|sha256sum/).filter({ hasText: "curl" }).first().innerText()
      expect(await machine.run("bash", ["-c", install])).toMatchObject({ code: 0 })
      await dialog.getByRole("button", { name: "Criar código" }).click()
      const code = await dialog.getByText(/^rac_/).innerText()
      const connected = await machine.run(program, ["connect", platform.url], `${code}\n`)
      expect(connected, connected.out).toMatchObject({ code: 0 })
      expect(connected.out).toContain(host)
      expect(connected.out, "o código não aparece").not.toContain(code)
      await expect(dialog.getByRole("status")).toContainText("Máquina ligada")
      const again = await machine.run(program, ["connect", platform.url], `${code}\n`)
      expect(again.code, "o código serve uma vez").not.toBe(0)
      const file = await stat(join(machine.home, `.config/remote-agents/editor/${host}.json`))
      expect(file.mode & 0o077, "só a pessoa lê a credencial").toBe(0)
    })

    await test.step("um shell e os arquivos da sandbox, sem nada da máquina da pessoa", async () => {
      const seen = await machine.ssh(host, 'id -un; cd ~/workspace && pwd; echo "agente=[$SSH_AUTH_SOCK]"; env | grep -c ^AGENTD_ || true')
      expect(seen, seen.out).toMatchObject({ code: 0 })
      expect(seen.out).toContain("dev\n/home/dev/workspace\nagente=[]\n0")
      const sent = await machine.run("sftp", ["-F", join(machine.home, ".ssh/config"), "-b", "-", host], `put ${program} workspace/enviado\nls workspace\n`)
      expect(sent, sent.out).toMatchObject({ code: 0 })
      const back = await machine.ssh("-o", "ExitOnForwardFailure=yes", "-R", "18999:localhost:22", host, "true")
      expect(back.code, "nada volta da sandbox para a máquina").not.toBe(0)
      const out = await machine.ssh(host, "curl -sk -o /dev/null -m 20 -w '%{http_connect}' https://proibido.example.com/ || true")
      expect(out.out, "a rede é a da sandbox").toContain("403")
    })

    await test.step("o commit é da pessoa", async () => {
      const commit = "cd ~/workspace && git init -q autoria && cd autoria && git commit -q --allow-empty -m feito && git log -1 --format='%ae%n%B'"
      const { out } = await machine.ssh(host, commit)
      expect(out).toContain(person.email)
      expect(out).not.toMatch(/Co-authored-by|agente/i)
    })

    await test.step("ninguém mais o abre", async () => {
      const other = await newPerson("Bia")
      for (const api of [admin, other.api]) expect((await api.fetch("POST", path)).status()).toBe(404)
    })

    await test.step("conectado, segura a sandbox ligada, e o dono vê e corta", async () => {
      const open = machine.start("ssh", ["-F", join(machine.home, ".ssh/config"), host, "echo pronto; exec cat"])
      await expect(dialog.getByText(/^Conectado agora/)).toBeVisible()
      await expect.poll(async () => (await person.api.sandbox(id)).lifecycle?.awake).toBe("editor")
      await dialog.getByRole("button", { name: /^Encerrar o acesso/ }).click()
      expect((await open.ended).code, "a conexão aberta cai").not.toBe(0)
      const refused = await machine.ssh(host, "true")
      expect(refused.code).not.toBe(0)
      expect(refused.out).toContain("Crie outro código")
    })

    await test.step("a regra desligada derruba quem está conectado", async () => {
      const { code } = await person.api.send<{ code: string }>("POST", path)
      expect(await machine.run(program, ["connect", platform.url], `${code}\n`)).toMatchObject({ code: 0 })
      const open = machine.start("ssh", ["-F", join(machine.home, ".ssh/config"), host, "exec cat"])
      await expect(dialog.getByText(/^Conectado agora/)).toBeVisible()
      await editorRules(admin, {})
      expect((await open.ended).code).not.toBe(0)
      expect((await person.api.fetch("POST", path)).status()).toBe(403)
    })
  } finally {
    await editorRules(admin, {})
    await rm(machine.home, { recursive: true, force: true })
  }
})
