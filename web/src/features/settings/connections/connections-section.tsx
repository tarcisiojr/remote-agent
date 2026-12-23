import { useState } from "react"
import { PlusIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useConnections, useMyTeamAccounts } from "@/features/connections/use-connections"
import { LoadError } from "../load-error"
import { SettingsSection } from "../settings-section"
import { connectionCopy, type ConnectionDraft } from "../duplicate/drafts"
import { DuplicateForm } from "../duplicate/duplicate-form"
import { useDuplicate } from "../duplicate/use-duplicate"
import { NewConnectionForm } from "./connection-form"
import { ConnectionRow } from "./connection-row"
import { ReturnedAuthorization } from "./returned-authorization"
import type { UsageLinks } from "./usage-details"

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
  const ofTeams = useMyTeamAccounts(list.data?.length === 0)
  return (
    <SettingsSection
      id="connections"
      title="Contas de código"
      description="Suas contas do GitLab e do GitHub. O agente clona, envia branches, abre MRs ou PRs e comenta com elas. O acesso fica no cofre, nunca entra na sandbox e não é mostrado de novo."
    >
      <ReturnedAuthorization onChooseRepos={setChoosing} />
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
      {list.data && accounts.length === 0 && ofTeams.length > 0 && (
        <p className="max-w-[65ch] text-sm">
          Você já pode trabalhar nas sandboxes {ofTeams.length === 1 ? "do time" : "dos times"} {ofTeams.join(", ")} com
          a conta de código {ofTeams.length === 1 ? "dele" : "deles"}. Conecte uma sua para agir com o seu nome, criar
          gatilhos e ter sandboxes pessoais com repositório.
        </p>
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
          note="O acesso e os grupos em que ela é a preferida não vêm junto: conecte a nova conta com o dela."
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
