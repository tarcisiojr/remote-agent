/** Quem comanda o agente de um gatilho de repositório que age com a conta de um time. */
export interface Commanders {
  users: string[]
  /** Os liberados que não comandam, por serem contas do time. */
  ignored: string[]
}

/**
 * A mesma regra do servidor, para dizer antes de salvar: comandam os usuários das
 * contas pessoais do dono e quem ele liberou; uma conta do time, nunca.
 */
export function commandersOf(personal: string[], team: string[], allowed: string[]): Commanders {
  const has = (list: string[], name: string) => list.some((o) => o.toLowerCase() === name.toLowerCase())
  const users: string[] = []
  for (const name of [...personal, ...allowed]) {
    if (!has(team, name) && !has(users, name)) users.push(name)
  }
  return { users, ignored: allowed.filter((name) => has(team, name)) }
}
