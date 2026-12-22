import { useId, useState } from "react"
import { ChevronDownIcon, PencilIcon, PlusIcon } from "lucide-react"

import { GitHubIcon, GitLabIcon } from "@/components/brand-icons"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { connectionsAt, useConnections } from "@/features/connections/use-connections"
import type { Connection } from "@/lib/api"
import { SCM } from "@/lib/scm"
import { cn } from "@/lib/utils"
import { LoadError } from "../load-error"
import { SettingsSection } from "../settings-section"
import { connectionCopy, type ConnectionDraft } from "../duplicate/drafts"
import { DuplicateForm } from "../duplicate/duplicate-form"
import { RowMenu } from "../duplicate/row-menu"
import { useDuplicate } from "../duplicate/use-duplicate"
import { EditConnectionForm, NewConnectionForm } from "./connection-form"
import { ConnectionRepos } from "./connection-repos"
import { DeleteConnectionDialog } from "./delete-connection"
import { TokenPermissions } from "./token-permissions"
import type { UsageLinks } from "./usage-details"

const ICONS = { gitlab: GitLabIcon, github: GitHubIcon }

/** As contas da pessoa no GitLab e no GitHub: quantas ela usar, em qualquer servidor. */
export function ConnectionsSection(links: UsageLinks) {
  const list = useConnections()
  const [adding, setAdding] = useState(false)
  // Fechado o formulário, o foco volta para o botão que o abriu.
  const [closed, setClosed] = useState(false)
  // A conta recém-conectada cujos repositórios falta escolher.
  const [choosing, setChoosing] = useState("")
  const copy = useDuplicate<{ id: string; from: string; draft: ConnectionDraft }>()
  const accounts = list.data ?? []
  return (
    <SettingsSection
      id="connections"
      title="Contas de código"
      description="Suas contas do GitLab e do GitHub. O agente clona, envia branches, abre MRs ou PRs e comenta com elas. O token fica no cofre, nunca entra na sandbox e não é mostrado de novo."
    >
      {list.isPending && <Skeleton className="h-16 w-full max-w-2xl" />}
      {list.isError && <LoadError what="as contas" error={list.error} onRetry={() => void list.refetch()} />}
      {accounts.length > 0 && (
        <ul className="flex max-w-2xl flex-col divide-y divide-border border-y border-border">
          {accounts.map((c) => (
            <ConnectionRow
              key={c.id}
              connection={c}
              accounts={accounts}
              links={links}
              choosing={c.id === choosing}
              onDuplicate={(from) => {
                setAdding(false)
                copy.start({ id: c.id, from: c.name, draft: connectionCopy(c, accounts) }, from)
              }}
            />
          ))}
        </ul>
      )}
      {list.data && (accounts.length === 0 || adding) && (
        <NewConnectionForm
          accounts={accounts}
          onChooseRepos={setChoosing}
          onDone={() => {
            setAdding(false)
            setClosed(true)
          }}
        />
      )}
      {copy.copying && (
        <DuplicateForm
          key={copy.copying.id}
          from={copy.copying.from}
          note="O token e os grupos em que ela é a preferida não vêm junto: informe um token para a nova conta."
          focus="connection-name"
          onCancel={copy.close}
        >
          <NewConnectionForm
            accounts={accounts}
            copy={copy.copying}
            onChooseRepos={(id) => {
              copy.leave()
              setChoosing(id)
            }}
            onDone={copy.close}
          />
        </DuplicateForm>
      )}
      {accounts.length > 0 && !adding && !copy.copying && (
        <Button
          variant="outline"
          size="sm"
          className="self-start pointer-coarse:h-11"
          autoFocus={closed && !choosing}
          onClick={() => setAdding(true)}
        >
          <PlusIcon data-icon="inline-start" />
          Conectar outra conta
        </Button>
      )}
    </SettingsSection>
  )
}

function ConnectionRow({
  connection: c,
  accounts,
  links,
  choosing,
  onDuplicate,
}: {
  connection: Connection
  accounts: Connection[]
  links: UsageLinks
  /** Já abre a lista de repositórios. */
  choosing: boolean
  onDuplicate: (from: HTMLElement | null) => void
}) {
  const [editing, setEditing] = useState(false)
  const [edited, setEdited] = useState(false)
  // Com uma conta só, o que o token permite já aparece, sem um clique a mais.
  const [showing, setShowing] = useState(accounts.length === 1)
  const [listing, setListing] = useState(choosing)
  const permissions = useId()
  const repositories = useId()
  const shared = connectionsAt(accounts, c.baseUrl).length > 1
  const Icon = ICONS[c.provider]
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
            <h3 className="truncate text-sm font-medium" title={c.name}>
              {c.name}
            </h3>
            {shared && c.default && <Badge variant="outline">Padrão</Badge>}
          </div>
          <p className="text-xs break-words text-muted-foreground">
            {SCM[c.provider].name} · <span className="font-mono">@{c.username}</span> em{" "}
            <span className="font-mono">{c.baseUrl}</span>
          </p>
          {c.scopes.length > 0 && (
            <p className="text-xs break-words text-muted-foreground">
              Preferida em <span className="font-mono">{c.scopes.join(", ")}</span>
            </p>
          )}
          {!c.repositories.all && (
            <p className="text-xs text-muted-foreground">
              {c.repositories.only.length === 0
                ? "Nenhum repositório liberado"
                : c.repositories.only.length === 1
                  ? "Só em 1 repositório ou grupo"
                  : `Só em ${c.repositories.only.length} repositórios ou grupos`}
            </p>
          )}
        </div>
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
          <RowMenu
            name={c.name}
            onDuplicate={onDuplicate}
            remove={(open, setOpen) => (
              <DeleteConnectionDialog connection={c} links={links} open={open} onOpenChange={setOpen} />
            )}
          />
        </div>
      </div>
      <div id={repositories} hidden={!listing} className="pt-4 pb-2 sm:pl-7">
        {listing && <ConnectionRepos connection={c} links={links} onClose={() => setListing(false)} />}
      </div>
      <div id={permissions} hidden={!showing} className="pt-4 pb-2 sm:pl-7">
        {showing && <TokenPermissions connection={c} />}
      </div>
    </li>
  )
}
