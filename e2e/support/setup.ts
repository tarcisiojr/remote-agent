import { readFileSync } from "node:fs"
import { join } from "node:path"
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
  const script = readFileSync(join(import.meta.dirname, "../platform/eco.sh")).toString("base64")
  await admin.send("POST", "/api/v1/agents/custom", {
    id: "eco",
    name: "Eco",
    args: ["eco"],
    prompt: "argument",
    hosts: [],
    env: [],
    install: `RUN echo ${script} | base64 -d > $AGENT_HOME/bin/eco && chmod 755 $AGENT_HOME/bin/eco`,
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
