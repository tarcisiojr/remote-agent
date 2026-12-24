import { readFileSync } from "node:fs"
import { join } from "node:path"
import { gzipSync } from "node:zlib"
import { expect } from "@playwright/test"

import { Api } from "./api.ts"
import { adminPassword, platform } from "./platform.ts"

interface Agent {
  id: string
  build?: string
  buildLog?: string
}

/**
 * Troca a senha inicial do administrador e cadastra o agente de mentira pelo
 * mesmo caminho de um de verdade: a plataforma constrói a imagem dele e a monta
 * nas sandboxes.
 */
export default async function setup() {
  const admin = await Api.login(platform.admin.email, platform.admin.firstPassword, adminPassword)
  const install = (name: string) => {
    const source = readFileSync(join(import.meta.dirname, `../platform/${name}.sh`), "utf8")
    // Comprimido e sem os comentários: a instalação de um agente tem até 8000 caracteres.
    const script = gzipSync(source.replace(/^ *#(?!!).*\n/gm, "")).toString("base64")
    return `RUN echo ${script} | base64 -d | gunzip > $AGENT_HOME/bin/${name} && chmod 755 $AGENT_HOME/bin/${name}`
  }
  await admin.send("POST", "/api/v1/agents/custom", {
    id: "eco",
    name: "Eco",
    args: ["eco"],
    prompt: "argument",
    hosts: [],
    env: [],
    // O claude vem junto: a plataforma já o conhece, e não deixa cadastrar outro.
    install: `${install("eco")}\n${install("claude")}`,
  })
  await expect
    .poll(
      async () => {
        const { items } = await admin.send<{ items: Agent[] }>("GET", "/api/v1/agents")
        const eco = items.find((a) => a.id === "eco")
        if (eco?.build === "failed") throw new Error(`o agente eco não foi instalado:\n${eco.buildLog}`)
        return eco?.build
      },
      { message: "instalação do agente eco", timeout: 120_000 }
    )
    .toBe("ready")
  await admin.send("PUT", "/api/v1/agents", { enabled: ["eco"], default: "eco" })
  await admin.close()
}
