import { docker } from "./docker.ts"
import { platform } from "./platform.ts"

/**
 * Faz os logins de uma pessoa parecerem começados, ou usados pela última vez, há mais
 * tempo. Vai direto ao banco: o menor prazo que a API aceita é maior que um cenário.
 */
export async function ageLogins(email: string, what: "started" | "used", minutes: number) {
  const back = (column: string) => `${column} = ${column} - interval '${minutes} minutes'`
  const set = what === "used" ? back("last_seen_at") : `${back("created_at")}, ${back("expires_at")}`
  await docker(
    "exec", `${platform.run}-postgres-1`, "psql", "-U", "ra", "-d", "remote_agents", "-v", "ON_ERROR_STOP=1",
    "-c", `UPDATE web_sessions SET ${set} WHERE user_id = (SELECT id FROM users WHERE email = '${email}')`
  )
}
