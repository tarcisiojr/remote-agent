import { join } from "node:path"

import { ROOT } from "./compose.ts"
import { docker } from "./docker.ts"
import { platform } from "./platform.ts"

export const BACKUP_IMAGE = `remote-agents-e2e/backup:${platform.run}`

/** Constrói a imagem do backup uma vez, antes dos testes: cada worker construiria a sua, com o mesmo nome. */
export default async function buildBackupImage() {
  await docker("build", "-q", "-t", BACKUP_IMAGE, "--label", `remote-agents.instance=${platform.run}`, "-f", join(ROOT, "scripts/backup/Dockerfile"), ROOT)
}
