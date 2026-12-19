import { StrictMode } from "react"
import { createRoot } from "react-dom/client"
import { QueryClient, QueryClientProvider } from "@tanstack/react-query"

import "./index.css"
import App from "./App.tsx"
import { ThemeProvider } from "@/components/theme-provider.tsx"
import { Toaster } from "@/components/ui/sonner"
import { AuthGate } from "@/features/auth/auth-gate"
import { TooltipProvider } from "@/components/ui/tooltip"
import { api } from "@/lib/api"
import { applyThemeCss } from "@/lib/org-theme"

const queryClient = new QueryClient()

// O tema da empresa carrega antes da primeira pintura, para a tela não piscar.
await applyThemeCss(api.themeCssUrl(null))

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <ThemeProvider>
      <QueryClientProvider client={queryClient}>
        <TooltipProvider>
          <AuthGate>
            <App />
          </AuthGate>
          <Toaster position="bottom-right" containerAriaLabel="Avisos" />
        </TooltipProvider>
      </QueryClientProvider>
    </ThemeProvider>
  </StrictMode>
)
