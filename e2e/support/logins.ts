import { docker } from "./docker.ts"
import { platform } from "./platform.ts"

/**
 * Faz os logins de uma pessoa parecerem começados, ou usados pela última vez, há mais
 * tempo. Vai direto ao banco: o menor prazo que a API aceita é maior que um cenário.
 */
export async function ageLogins(email: string, what: "started" | "used", minutes: number) {
  const back = (column: string) => `${column} = ${column} - interval '${minutes} minutes'`
  const set = what === "used" ? back("last_seen_at") : `${back("created_at")}, ${back("expires_at")}`
  await sql(`UPDATE web_sessions SET ${set} WHERE user_id = (SELECT id FROM users WHERE email = '${email}')`)
}

/** O dono de uma sessão conduzida fica ausente: dar o controle também conta como uso, e envelhece junto. */
export async function ageOwner(email: string, minutes: number) {
  await sql(
    `UPDATE session_drives SET created_at = created_at - interval '${minutes} minutes'
     WHERE share_id IN (SELECT id FROM session_shares WHERE owner_id = (SELECT id FROM users WHERE email = '${email}'))`
  )
  await ageLogins(email, "used", minutes)
}

async function sql(command: string) {
  await docker(
    "exec", `${platform.run}-postgres-1`, "psql", "-U", "ra", "-d", "remote_agents", "-v", "ON_ERROR_STOP=1",
    "-c", command
  )
}
