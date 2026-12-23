const MESSAGES: Record<string, string> = {
  expired: "O login demorou demais ou foi aberto em outra janela. Tente de novo.",
  failed: "O provedor não confirmou o login. Tente de novo.",
  unavailable: "Esta forma de entrar está fora do ar ou foi desligada. Tente outra ou fale com a administração.",
  not_allowed: "Esta conta não tem acesso à plataforma. Peça a liberação à administração.",
}

/** Mensagem do erro que o login deixou no endereço (`?login_error=`), ou null. */
export function loginErrorMessage(search: string): string | null {
  const params = new URLSearchParams(search)
  // Quem autorizava uma conta de código voltou sem sessão.
  if (params.get("connection_error") === "session") {
    return "Sua sessão terminou enquanto você autorizava a conta de código. Entre e conecte a conta de novo."
  }
  const code = params.get("login_error")
  return code ? (MESSAGES[code] ?? MESSAGES.failed) : null
}
