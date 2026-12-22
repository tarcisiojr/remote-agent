import { resolve } from "node:path"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vitest/config"

export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      "@": resolve(import.meta.dirname, "./src"),
    },
  },
  // Os exemplos de webhook ficam fora daqui, como em vite.config.ts.
  server: { fs: { allow: [".", "../examples/webhooks"] } },
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    // Só pega teste travado. Um que preenche um formulário inteiro leva 1 s, e
    // passava dos 5 s do padrão numa máquina carregada.
    testTimeout: 20_000,
    coverage: {
      provider: "v8",
      include: ["src/lib/**/*.ts", "src/features/**/*.{ts,tsx}"],
      exclude: ["**/*.test.ts", "**/*.test.tsx", "src/lib/utils.ts"],
      thresholds: {
        // Meta do projeto: 95% no conjunto. Estes pisos só sobem.
        lines: 95,
        statements: 95,
        functions: 95,
        branches: 88,
        "src/{lib,features}/**/*.ts": { lines: 90, functions: 90, branches: 85, statements: 90 },
        "src/features/**/*.tsx": { lines: 95, functions: 92, branches: 85, statements: 95 },
      },
    },
  },
})
