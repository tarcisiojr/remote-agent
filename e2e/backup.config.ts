import { defineConfig } from "@playwright/test"

import base from "./playwright.config.ts"

// make backup-check: à parte dos cenários, porque a cópia leva o banco inteiro.
export default defineConfig(base, {
  testDir: "backup",
  timeout: 180_000,
  globalSetup: ["./support/setup.ts", "./support/backup-image.ts"],
})
