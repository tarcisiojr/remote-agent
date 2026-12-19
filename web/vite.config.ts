import { resolve } from "node:path"
import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vite"

// Control plane local (make up expõe em localhost:8090); ele repassa terminais ao Relay.
const apiTarget = process.env.API_URL ?? "http://localhost:8090"

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": resolve(import.meta.dirname, "./src"),
    },
  },
  server: {
    port: 5173,
    strictPort: true,
    // O relatório de cobertura não faz parte da interface: sem isto, rodar os
    // testes recarregaria a página aberta.
    watch: { ignored: ["**/coverage/**"] },
    proxy: {
      // /api → control plane, incluindo os WebSockets dos terminais.
      "/api": {
        target: apiTarget,
        ws: true,
      },
    },
  },
})
