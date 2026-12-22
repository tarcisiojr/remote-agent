import { useState, type ReactElement } from "react"
import { useMutation } from "@tanstack/react-query"
import {
  CopyPlusIcon,
  ExternalLinkIcon,
  FolderGit2Icon,
  PauseIcon,
  PencilIcon,
  PlayIcon,
  Trash2Icon,
} from "lucide-react"

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { canChooseAccount, useSandboxAccounts } from "@/features/connections/use-connections"
import { useOrigin } from "@/features/teams/use-teams"
import { api } from "@/lib/api"
import { lifecycleText } from "@/lib/lifecycle"
import { allows } from "@/lib/permissions"
import { openPreview } from "@/lib/preview"
import { canOpenSessions, type SandboxView } from "../sessions/model"
import { AccountDialog } from "./account-dialog"
import { CostLabel } from "./cost-label"
import { KeepingItems } from "./keeping-items"
import { RenameDialog } from "./rename-dialog"
import { SaveBlueprintDialog } from "./save-blueprint-dialog"
import { useSandboxActions } from "./use-sandbox-actions"
import { toastError } from "@/lib/toast-error"

/**
 * O que a pessoa pode fazer numa sandbox: suspender, retomar, renomear, salvar
 * como blueprint, decidir quanto ela dura, abrir as portas no navegador e apagar.
 */
export function SandboxMenu({ sandbox, trigger }: { sandbox: SandboxView; trigger: ReactElement }) {
  const [saving, setSaving] = useState(false)
  const [renaming, setRenaming] = useState(false)
  const [choosingAccount, setChoosingAccount] = useState(false)
  const { possible, actions, suspend, resume, askDelete, dialogs } = useSandboxActions(sandbox)
  const renames = allows(sandbox, "sandbox:rename")
  const mayChooseAccount = allows(sandbox, "sandbox:account")
  const accounts = useSandboxAccounts(sandbox.teamId, mayChooseAccount)
  // Enquanto ela é criada, o clone ainda está saindo com a conta atual.
  const choosesAccount =
    mayChooseAccount &&
    sandbox.state !== "provisioning" &&
    canChooseAccount(accounts, sandbox.repoUrl, sandbox.connectionId)
  const copies = allows(sandbox, "sandbox:open") && (sandbox.state === "running" || sandbox.state === "suspended")
  const origin = useOrigin()(sandbox)
  const next = lifecycleText(sandbox.lifecycle, new Date())

  const preview = useMutation({
    mutationFn: (port: number) => openPreview(() => api.openPreview(sandbox.id, port).then((r) => r.url)),
    onError: toastError("Não foi possível abrir a porta"),
  })

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger render={trigger} />
        <DropdownMenuContent align="start" className="w-64">
          <DropdownMenuGroup>
            <DropdownMenuLabel className="font-mono">{sandbox.id}</DropdownMenuLabel>
            {sandbox.repoUrl && (
              <DropdownMenuLabel className="truncate font-mono text-xs font-normal text-muted-foreground">
                {sandbox.repoUrl.replace(/^https:\/\//, "")}
                {sandbox.branch ? ` @ ${sandbox.branch}` : ""}
              </DropdownMenuLabel>
            )}
            {origin && (
              <DropdownMenuLabel className="truncate text-xs font-normal text-muted-foreground first-letter:uppercase">
                {origin}
              </DropdownMenuLabel>
            )}
            {next && (
              <DropdownMenuLabel className="text-xs font-normal text-pretty text-muted-foreground">
                {next.full}
              </DropdownMenuLabel>
            )}
          </DropdownMenuGroup>
          <DropdownMenuSeparator />
          <DropdownMenuGroup>
            {actions.includes("suspend") && (
              <DropdownMenuItem onClick={suspend}>
                <PauseIcon />
                Suspender
              </DropdownMenuItem>
            )}
            {actions.includes("resume") && (
              <DropdownMenuItem onClick={resume}>
                <PlayIcon />
                Retomar
              </DropdownMenuItem>
            )}
            {renames && (
              <DropdownMenuItem onClick={() => setRenaming(true)}>
                <PencilIcon />
                Renomear
              </DropdownMenuItem>
            )}
            {choosesAccount && (
              <DropdownMenuItem onClick={() => setChoosingAccount(true)}>
                <FolderGit2Icon />
                Trocar conta de código
              </DropdownMenuItem>
            )}
            {copies && (
              <DropdownMenuItem onClick={() => setSaving(true)}>
                <CopyPlusIcon />
                Salvar como blueprint
              </DropdownMenuItem>
            )}
            {actions.includes("delete") && (
              <DropdownMenuItem variant="destructive" onClick={askDelete}>
                <Trash2Icon />
                Apagar sandbox
              </DropdownMenuItem>
            )}
            {possible.length === 0 && <DropdownMenuItem disabled>Aguarde a operação em andamento</DropdownMenuItem>}
            {possible.length > 0 && actions.length === 0 && !renames && (
              <DropdownMenuItem disabled>Só o dono altera esta sandbox</DropdownMenuItem>
            )}
          </DropdownMenuGroup>
          <KeepingItems sandbox={sandbox} />
          {allows(sandbox, "sandbox:preview") && canOpenSessions(sandbox) && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuGroup>
                <DropdownMenuLabel className="text-xs font-normal text-muted-foreground">
                  Abrir no navegador
                </DropdownMenuLabel>
                {sandbox.ports.map((port) => (
                  <DropdownMenuItem key={port} onClick={() => preview.mutate(port)}>
                    <ExternalLinkIcon />
                    Porta <span className="font-mono">{port}</span>
                  </DropdownMenuItem>
                ))}
                {sandbox.ports.length === 0 && <DropdownMenuItem disabled>Nenhuma porta aberta</DropdownMenuItem>}
              </DropdownMenuGroup>
            </>
          )}
          {allows(sandbox, "sandbox:cost") && <CostLabel sandbox={sandbox} />}
        </DropdownMenuContent>
      </DropdownMenu>

      <AccountDialog sandbox={sandbox} open={choosingAccount} onOpenChange={setChoosingAccount} />
      <RenameDialog sandbox={sandbox} open={renaming} onOpenChange={setRenaming} />
      <SaveBlueprintDialog
        sandboxId={sandbox.id}
        originTeam={sandbox.originTeam}
        accountTeam={sandbox.accountTeam}
        open={saving}
        onOpenChange={setSaving}
      />

      {dialogs}
    </>
  )
}
