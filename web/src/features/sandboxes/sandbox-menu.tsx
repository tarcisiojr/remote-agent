import { useState, type ReactElement } from "react"
import { useMutation } from "@tanstack/react-query"
import {
  ArrowRightLeftIcon,
  CodeXmlIcon,
  CopyPlusIcon,
  VariableIcon,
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
import { HandoffDialog } from "@/features/handoff/handoff-dialog"
import { EditorDialog } from "@/features/editor/editor-dialog"
import { useEditors } from "@/features/editor/use-editors"
import { BlockedHostsDialog, BlockedHostsItem } from "@/features/network/blocked-hosts"
import { useHandoff } from "@/features/handoff/use-handoffs"
import { useOrigin } from "@/features/teams/use-teams"
import { SandboxVariablesDialog } from "@/features/variables/sandbox-variables"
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
  const [seeingBlocked, setSeeingBlocked] = useState(false)
  const [seeingVariables, setSeeingVariables] = useState(false)
  const [openingEditor, setOpeningEditor] = useState(false)
  const [handingOff, setHandingOff] = useState(false)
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
            {allows(sandbox, "sandbox:handoff") && sandbox.repoUrl && (
              <HandoffItem sandbox={sandbox} onSelect={() => setHandingOff(true)} />
            )}
            <EditorItem sandbox={sandbox} onSelect={() => setOpeningEditor(true)} />
            {allows(sandbox, "sandbox:variables") && (
              <DropdownMenuItem onClick={() => setSeeingVariables(true)}>
                <VariableIcon />
                Variáveis
              </DropdownMenuItem>
            )}
            {allows(sandbox, "sandbox:network") && (
              <BlockedHostsItem sandbox={sandbox} onSelect={() => setSeeingBlocked(true)} />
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
      <BlockedHostsDialog sandbox={sandbox} open={seeingBlocked} onOpenChange={setSeeingBlocked} />
      <SandboxVariablesDialog sandbox={sandbox} open={seeingVariables} onOpenChange={setSeeingVariables} />
      <EditorDialog sandbox={sandbox} open={openingEditor} onOpenChange={setOpeningEditor} />
      <HandoffDialog sandbox={sandbox} open={handingOff} onOpenChange={setHandingOff} />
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

/**
 * Só some quando se sabe que a política não deixa. Desligada, a sandbox não diz o que
 * foi enviado; uma oferta que já espera continua ao alcance, para dar para cancelar.
 */
function HandoffItem({ sandbox, onSelect }: { sandbox: SandboxView; onSelect: () => void }) {
  const { data } = useHandoff(sandbox.id)
  if (data && !data.policy.handoff.value) {
    return null
  }
  const off = sandbox.state !== "running" && !data?.offer
  return (
    <DropdownMenuItem disabled={off} onClick={onSelect}>
      <ArrowRightLeftIcon />
      <span className="flex min-w-0 flex-col">
        Passar adiante
        {off && <span className="text-xs">Retome a sandbox para isso</span>}
        {data?.offer && <span className="text-xs text-muted-foreground">Esperando {data.offer.name}</span>}
      </span>
    </DropdownMenuItem>
  )
}

function EditorItem({ sandbox, onSelect }: { sandbox: SandboxView; onSelect: () => void }) {
  const { usable, connected } = useEditors(sandbox)
  return (
    usable && (
      <DropdownMenuItem onClick={onSelect}>
        <CodeXmlIcon />
        Abrir no editor
        {connected > 0 && (
          <span className="ml-auto text-xs text-muted-foreground">
            {connected === 1 ? "1 ligado" : `${connected} ligados`}
          </span>
        )}
      </DropdownMenuItem>
    )
  )
}
