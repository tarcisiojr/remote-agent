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
  test: {
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    coverage: {
      provider: "v8",
      include: ["src/lib/**/*.ts", "src/features/**/*.{ts,tsx}"],
      exclude: ["**/*.test.ts", "**/*.test.tsx", "src/lib/utils.ts"],
      thresholds: {
        // A meta de 90% vale para a lógica de negócio (lib e hooks de domínio).
        "src/{lib,features}/**/*.ts": { lines: 90, functions: 90, branches: 85, statements: 90 },
        // As telas estão sendo cobertas aos poucos: este piso só sobe.
        "src/features/**/*.tsx": { lines: 60, functions: 62, branches: 62, statements: 60 },
      },
    },
  },
})
