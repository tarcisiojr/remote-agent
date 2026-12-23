import { useId, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { ChevronDownIcon, PencilIcon, TriangleAlertIcon } from "lucide-react"

import { GitHubIcon, GitLabIcon } from "@/components/brand-icons"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { appAt, useAuthorize } from "@/features/connections/authorization"
import { connectionsAt } from "@/features/connections/use-connections"
import { api, type Connection, type TeamAccount } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { hostOf, SCM } from "@/lib/scm"
import { cn } from "@/lib/utils"
import { RowMenu } from "../duplicate/row-menu"
import { AuthorizeButton } from "./connect-with-app"
import { EditConnectionForm } from "./connection-form"
import { ConnectionRepos } from "./connection-repos"
import { InstallationForm } from "./installation"
import { DeleteConnectionButton, DeleteConnectionDialog } from "./delete-connection"
import { TokenPermissions } from "./token-permissions"
import type { UsageLinks } from "./usage-details"

const DATE = new Intl.DateTimeFormat("pt-BR", { dateStyle: "short" })
const ICONS = { gitlab: GitLabIcon, github: GitHubIcon }

/** Uma conta na lista, com o que dá para fazer nela. Na de um time, quem só o integra vê sem mudar. */
export function ConnectionRow({
  connection: c,
  accounts,
  links,
  choosing,
  readOnly = false,
  people = 0,
  anyRepo = true,
  onDuplicate,
}: {
  connection: TeamAccount
  accounts: Connection[]
  links: UsageLinks
  /** Já abre a lista de repositórios. */
  choosing: boolean
  readOnly?: boolean
  /** Quantas pessoas a conta de um time alcança. */
  people?: number
  /** A lista dela pode ser "todos". */
  anyRepo?: boolean
  onDuplicate?: (from: HTMLElement | null) => void
}) {
  const [editing, setEditing] = useState(false)
  const [edited, setEdited] = useState(false)
  // Com uma conta só, o que o token permite já aparece, sem um clique a mais.
  const [showing, setShowing] = useState(accounts.length === 1 && !c.teamId && !c.reconnect)
  const [listing, setListing] = useState(choosing)
  // A escolha pode chegar depois da linha: a lista de contas às vezes recarrega antes.
  const [chosen, setChosen] = useState(choosing)
  if (chosen !== choosing) {
    setChosen(choosing)
    if (choosing) setListing(true)
  }
  const permissions = useId()
  const repositories = useId()
  const shared = connectionsAt(accounts, c.baseUrl).length > 1
  const Icon = ICONS[c.provider]
  const Heading = c.teamId ? "h4" : "h3"
  if (editing) {
    return (
      <li className="py-4">
        <EditConnectionForm
          connection={c}
          accounts={accounts}
          onChooseRepos={() => setListing(true)}
          onDone={() => {
            setEditing(false)
            setEdited(true)
          }}
        />
      </li>
    )
  }
  return (
    <li className="flex flex-col py-3">
      <div className="flex flex-wrap items-start gap-x-3 gap-y-2">
        <Icon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
        <div className="flex min-w-0 flex-1 basis-48 flex-col gap-0.5">
          <div className="flex min-w-0 items-center gap-2">
            <Heading className="truncate text-sm font-medium" title={c.name}>
              {c.name}
            </Heading>
            {shared && c.default && <Badge variant="outline">Padrão</Badge>}
          </div>
          <p className="text-xs break-words text-muted-foreground">
            {SCM[c.provider].name} · <span className="font-mono">@{c.username}</span> em{" "}
            <span className="font-mono">{c.baseUrl}</span>
            {c.auth === "oauth" && !c.reconnect && " · acesso renovado pela plataforma"}
            {c.auth === "installation" && " · GitHub App instalado"}
          </p>
          {c.scopes.length > 0 && (
            <p className="text-xs break-words text-muted-foreground">
              Preferida em <span className="font-mono">{c.scopes.join(", ")}</span>
            </p>
          )}
          {c.createdBy && (
            <p className="text-xs break-words text-muted-foreground">
              Cadastrada por {c.createdBy} em {DATE.format(new Date(c.createdAt))}
            </p>
          )}
          {readOnly && c.repositories.only.length > 0 ? (
            <p className="text-xs break-words text-muted-foreground">
              Trabalha em{" "}
              <span className="font-mono wrap-anywhere">
                {c.repositories.only
                  .map((entry) =>
                    entry.slice(entry.lastIndexOf(hostOf(c.baseUrl) ?? "") + (hostOf(c.baseUrl)?.length ?? 0) + 1)
                  )
                  .join(", ")}
              </span>
            </p>
          ) : (
            !c.repositories.all && (
              <p className="text-xs text-muted-foreground">
                {c.repositories.only.length === 0
                  ? "Nenhum repositório liberado"
                  : c.repositories.only.length === 1
                    ? `Só em 1 repositório${c.auth === "installation" ? "" : " ou grupo"}`
                    : `Só em ${c.repositories.only.length} repositórios${c.auth === "installation" ? "" : " ou grupos"}`}
              </p>
            )
          )}
        </div>
        {!readOnly && (
          <div className="-my-1 ml-auto flex shrink-0 items-center gap-1">
            <Button
              variant="ghost"
              size="sm"
              className="pointer-coarse:h-11"
              aria-expanded={listing}
              aria-controls={repositories}
              aria-label={`Repositórios de ${c.name}`}
              onClick={() => setListing(!listing)}
            >
              Repositórios
              <ChevronDownIcon
                data-icon="inline-end"
                className={cn("motion-safe:transition-transform", listing && "rotate-180")}
              />
            </Button>
            {!c.reconnect && (
              <Button
                variant="ghost"
                size="sm"
                className="pointer-coarse:h-11"
                aria-expanded={showing}
                aria-controls={permissions}
                aria-label={`Permissões de ${c.name}`}
                onClick={() => setShowing(!showing)}
              >
                Permissões
                <ChevronDownIcon
                  data-icon="inline-end"
                  className={cn("motion-safe:transition-transform", showing && "rotate-180")}
                />
              </Button>
            )}
            <Button
              variant="ghost"
              size="icon-sm"
              className="pointer-coarse:size-11"
              aria-label={`Editar ${c.name}`}
              title="Editar"
              autoFocus={edited && !listing}
              onClick={() => setEditing(true)}
            >
              <PencilIcon />
            </Button>
            {onDuplicate ? (
              <RowMenu
                name={c.name}
                onDuplicate={onDuplicate}
                remove={(open, setOpen) => (
                  <DeleteConnectionDialog connection={c} links={links} open={open} onOpenChange={setOpen} />
                )}
              />
            ) : (
              <DeleteConnectionButton connection={c} links={links} />
            )}
          </div>
        )}
      </div>
      {c.reconnect &&
        (c.auth === "installation" ? (
          <StoppedInstallation connection={c} readOnly={readOnly} />
        ) : (
          <Reconnect connection={c} onEdit={() => setEditing(true)} />
        ))}
      <div id={repositories} hidden={!listing} className="pt-4 pb-2 sm:pl-7">
        {listing && (
          <ConnectionRepos
            connection={c}
            links={links}
            people={people}
            anyRepo={anyRepo}
            onClose={() => setListing(false)}
          />
        )}
      </div>
      <div id={permissions} hidden={!showing || !!c.reconnect} className="pt-4 pb-2 sm:pl-7">
        {showing && !c.reconnect && <TokenPermissions connection={c} />}
      </div>
    </li>
  )
}

const WHY: Record<NonNullable<Connection["reconnect"]>, (server: string) => string> = {
  refused: (server) => `O ${server} não renovou o acesso: ele foi revogado ou venceu sem uso.`,
  app_gone: () => "A aplicação que autorizava esta conta foi apagada por quem administra.",
  restored: () => "A plataforma voltou de um backup, e o acesso guardado nele já não vale.",
  suspended: () => "A instalação do App foi suspensa. Quem a suspendeu precisa reativá-la no servidor.",
  removed: () => "O App foi desinstalado. Instale-o de novo nos repositórios do time.",
  renamed: () => "O App mudou de nome no servidor, e a conta passaria a agir como outro usuário.",
}

/** Por que a conta pelo App parou, no lugar do motivo de uma autorização. */
const WHY_INSTALLED: typeof WHY = {
  ...WHY,
  app_gone: () => "A aplicação dela foi apagada por quem administra a plataforma.",
  restored: () => "A plataforma voltou de um backup. Confirme que esta cópia pode agir pelo App.",
}

/** A conta do time pelo App parou: quem cuida dela confirma a instalação; os outros veem o motivo. */
function StoppedInstallation({ connection: c, readOnly }: { connection: Connection; readOnly: boolean }) {
  const [confirming, setConfirming] = useState(false)
  if (!c.reconnect) return null
  return (
    <div className="flex flex-col items-start gap-2 pt-2 sm:pl-7">
      <p className="flex max-w-[65ch] gap-2 text-sm">
        <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />
        <span>
          <strong className="font-medium">Conta parada.</strong> {WHY_INSTALLED[c.reconnect](SCM[c.provider].name)}{" "}
          Sandboxes e gatilhos do time que a usam estão parados no git
          {readOnly ? " até um maintainer confirmar a instalação." : ", e voltam assim que você confirmar."}
        </span>
      </p>
      {!readOnly &&
        (confirming ? (
          <InstallationForm connection={c} onDone={() => setConfirming(false)} />
        ) : (
          <Button size="sm" className="pointer-coarse:h-11" onClick={() => setConfirming(true)}>
            Confirmar a instalação
          </Button>
        ))}
    </div>
  )
}

/** A conta parou, e só a pessoa a põe para funcionar de novo. */
function Reconnect({ connection: c, onEdit }: { connection: Connection; onEdit: () => void }) {
  const options = useQuery({ queryKey: queryKeys.connectionOptions, queryFn: () => api.getConnectionOptions() })
  const authorize = useAuthorize()
  const app = appAt(options.data, c.provider, c.baseUrl)
  if (!c.reconnect) return null
  return (
    <div className="flex flex-col items-start gap-2 pt-2 sm:pl-7">
      <p className="flex max-w-[65ch] gap-2 text-sm">
        <TriangleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />
        <span>
          <strong className="font-medium">Conecte de novo.</strong> {WHY[c.reconnect](SCM[c.provider].name)} Sandboxes e
          gatilhos que usam a conta estão parados no git, e voltam assim que você conectar.
        </span>
      </p>
      {app ? (
        <AuthorizeButton
          provider={c.provider}
          label="Conectar de novo"
          pending={authorize.isPending}
          onClick={() => authorize.mutate({ connectionId: c.id })}
        />
      ) : (
        options.data &&
        (options.data.tokensOff ? (
          <p className="text-sm text-muted-foreground">
            Peça a quem administra que cadastre a aplicação deste servidor em Acesso.
          </p>
        ) : (
          <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={onEdit}>
            Usar um token pessoal
          </Button>
        ))
      )}
    </div>
  )
}
