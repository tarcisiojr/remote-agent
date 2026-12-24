import { useQuery } from "@tanstack/react-query"

import { Badge } from "@/components/ui/badge"
import { useMe } from "@/features/auth/auth-gate"
import { api } from "@/lib/api"
import { issuerHost } from "@/lib/mcp-servers"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"
import { McpConnection } from "./mcp-connection"

const ORIGIN = { organization: "da organização", team: "de um time", person: "seu" }

/** As conexões da pessoa, também a servidores que ela não recebe mais: é onde ela as desfaz. */
export function OwnMcpLogins() {
  const uses = allows(useMe(), "agents:use")
  const list = useQuery({ queryKey: queryKeys.mcpLogins, queryFn: () => api.listMcpLogins() })
  if (list.isError) {
    return <LoadError what="as suas conexões" error={list.error} onRetry={() => void list.refetch()} />
  }
  if (!list.data?.length) return null
  return (
    <SettingsGroupBlock title="Suas conexões a servidores MCP">
      <p className="max-w-[65ch] text-sm text-pretty text-muted-foreground">
        Os servidores em que você entrou com a sua conta, de qualquer perfil. O token fica na plataforma.
      </p>
      <ul aria-label="Suas conexões" className="flex flex-col divide-y divide-border border-y border-border">
        {list.data.map((l) => (
          <li key={l.serverId} className="flex flex-col gap-2 py-3">
            <div className="flex flex-col gap-0.5">
              <h4 className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm font-medium">
                <span className="font-mono break-all">{l.server}</span>
                {l.idle && <Badge variant="secondary">sem uso</Badge>}
              </h4>
              <p className="text-xs break-words text-muted-foreground">
                Servidor {ORIGIN[l.level]} · login em <span className="font-mono">{issuerHost(l.issuer)}</span>
                {l.idle && " · desligado, ou você não o recebe mais"}
              </p>
            </div>
            <McpConnection
              serverId={l.serverId}
              name={l.server}
              login={l}
              available={uses && !l.idle}
              tasks={l.unattended}
            />
          </li>
        ))}
      </ul>
    </SettingsGroupBlock>
  )
}
