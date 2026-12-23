const NAME = /^[A-Z_][A-Z0-9_]{0,63}$/

/** Valida o nome da variável; devolve a mensagem de erro ou null. */
export function validateVariableName(name: string): string | null {
  if (name === "" || NAME.test(name)) {
    return null
  }
  return "Use MAIÚSCULAS, números e _ (começando por letra ou _)."
}
