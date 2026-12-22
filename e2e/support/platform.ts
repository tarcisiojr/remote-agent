/** A plataforma desta execução, que o run.ts subiu. */
function need(name: string): string {
  const value = process.env[name]
  if (!value) throw new Error(`${name} não definida: rode os testes com make e2e`)
  return value
}

export const platform = {
  url: need("E2E_URL"),
  /** Nome da execução: projeto do compose e instância do control plane. */
  run: need("E2E_RUN"),
  report: need("E2E_REPORT"),
  /** Binários, certificados e o .env, com os segredos da execução. */
  dir: need("E2E_DIR"),
  admin: { email: need("E2E_ADMIN_EMAIL"), firstPassword: need("E2E_ADMIN_PASSWORD") },
}

/** Senha do administrador depois da troca obrigatória do primeiro acesso. */
export const adminPassword = `${platform.admin.firstPassword}-2`

export const REPO_URL = "https://git.example.com/acme/api.git"
