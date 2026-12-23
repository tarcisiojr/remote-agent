import { join } from "node:path"
import { defineConfig, devices } from "@playwright/test"

import { platform } from "./support/platform.ts"

export default defineConfig({
  testDir: "tests",
  globalSetup: "./support/setup.ts",
  outputDir: join(platform.report, "testes"),
  fullyParallel: true,
  workers: 3,
  // Uma falha intermitente é um defeito do teste ou do produto: não se repete.
  retries: 0,
  forbidOnly: !!process.env.CI,
  timeout: 90_000,
  // Criar uma sandbox numa máquina ocupada passa dos 5 s de fábrica.
  expect: { timeout: 30_000 },
  reporter: [
    ["list"],
    ["html", { outputFolder: join(platform.report, "html"), open: "never" }],
    // Para o scripts/flaky/repeat.py comparar as rodadas.
    ...(process.env.E2E_RESULTS ? [["json", { outputFile: process.env.E2E_RESULTS }] as const] : []),
    ...(process.env.CI ? [["github"] as const] : []),
  ],
  projects: [
    { name: "geral", testIgnore: ["plataforma/**", "chave/**"] },
    // Mudam ajustes da plataforma inteira: esperam os outros acabarem e rodam um por vez.
    { name: "plataforma", testMatch: "plataforma/**/*.spec.ts", dependencies: ["geral"], workers: 1 },
    // Reinicia o Relay e o control plane: precisa estar sozinho.
    { name: "chave", testMatch: "chave/**/*.spec.ts", dependencies: ["plataforma"] },
  ],
  use: {
    ...devices["Desktop Chrome"],
    baseURL: platform.url,
    locale: "pt-BR",
    actionTimeout: 15_000,
    trace: "retain-on-failure",
    screenshot: "only-on-failure",
  },
})
