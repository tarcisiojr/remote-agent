import { resolve } from "node:path"
import tailwindcss from "@tailwindcss/vite"
import react from "@vitejs/plugin-react"
import { defineConfig } from "vite"

// Control plane local (make up expõe em localhost:8090); ele repassa terminais ao Relay.
const apiTarget = process.env.API_URL ?? "http://localhost:8090"

// A porta padrão pode estar ocupada: WEB_PORT troca, aqui e no make up.
const port = Number(process.env.WEB_PORT) || 5173

// https://vite.dev/config/
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": resolve(import.meta.dirname, "./src"),
    },
  },
  server: {
    port,
    strictPort: true,
    // A tela de webhooks mostra os exemplos do repositório, que ficam fora daqui.
    fs: { allow: [".", "../examples/webhooks"] },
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
