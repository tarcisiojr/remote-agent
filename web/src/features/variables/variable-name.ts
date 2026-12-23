/** Com a CA do Relay configurada, o agentd define esta e não aceita outra no lugar. */
export const PLATFORM_CA = "NODE_EXTRA_CA_CERTS"

const NAME = /^[A-Z_][A-Z0-9_]{0,63}$/

/** Valida o nome da variável; devolve a mensagem de erro ou null. */
export function validateVariableName(name: string): string | null {
  if (name === "" || NAME.test(name)) {
    return null
  }
  return "Use MAIÚSCULAS, números e _ (começando por letra ou _)."
}
