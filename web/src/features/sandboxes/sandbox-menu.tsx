import { useState, type ReactElement } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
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
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { canChooseAccount, useConnections } from "@/features/connections/use-connections"
import { useOrigin } from "@/features/teams/use-teams"
import { api } from "@/lib/api"
import { lifecycleText } from "@/lib/lifecycle"
import { allows } from "@/lib/permissions"
import { openPreview } from "@/lib/preview"
import { runningLimit } from "@/lib/running-limit"
import { availableActions } from "@/lib/sandbox-state"
import { canOpenSessions, type SandboxView } from "../sessions/model"
import { AccountDialog } from "./account-dialog"
import { KeepingItems } from "./keeping-items"
import { RenameDialog } from "./rename-dialog"
import { RunningLimitDialog } from "./running-limit"
import { SaveBlueprintDialog } from "./save-blueprint-dialog"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/**
 * O que a pessoa pode fazer numa sandbox: suspender, retomar, renomear, salvar
 * como blueprint, decidir quanto ela dura, abrir as portas no navegador e apagar.
 */
export function SandboxMenu({ sandbox, trigger }: { sandbox: SandboxView; trigger: ReactElement }) {
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [saving, setSaving] = useState(false)
  const [renaming, setRenaming] = useState(false)
  const [choosingAccount, setChoosingAccount] = useState(false)
  const queryClient = useQueryClient()
  const possible = availableActions(sandbox.state)
  const actions = possible.filter((a) => allows(sandbox, `sandbox:${a}`))
  const renames = allows(sandbox, "sandbox:rename")
  const connections = useConnections()
  const choosesAccount =
    allows(sandbox, "sandbox:account") && canChooseAccount(connections.data, sandbox.repoUrl, sandbox.connectionId)
  const copies = allows(sandbox, "sandbox:open") && (sandbox.state === "running" || sandbox.state === "suspended")
  const origin = useOrigin()(sandbox)
  const next = lifecycleText(sandbox.lifecycle, new Date())

  const run = useMutation({
    mutationFn: async (action: "suspend" | "resume" | "delete") => {
      if (action === "suspend") {
        await api.suspendSandbox(sandbox.id)
      } else if (action === "resume") {
        await api.resumeSandbox(sandbox.id)
      } else {
        await api.deleteSandbox(sandbox.id)
      }
    },
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes }),
    onError: (err: Error) => {
      if (!runningLimit(err)) {
        toastError("Não foi possível concluir a ação")(err)
      }
    },
  })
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
              <DropdownMenuItem onClick={() => run.mutate("suspend")}>
                <PauseIcon />
                Suspender
              </DropdownMenuItem>
            )}
            {actions.includes("resume") && (
              <DropdownMenuItem onClick={() => run.mutate("resume")}>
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
              <DropdownMenuItem variant="destructive" onClick={() => setConfirmDelete(true)}>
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
        </DropdownMenuContent>
      </DropdownMenu>

      <AccountDialog sandbox={sandbox} open={choosingAccount} onOpenChange={setChoosingAccount} />
      <RenameDialog sandbox={sandbox} open={renaming} onOpenChange={setRenaming} />
      <SaveBlueprintDialog
        sandboxId={sandbox.id}
        originTeam={sandbox.originTeam}
        open={saving}
        onOpenChange={setSaving}
      />

      <RunningLimitDialog
        label={sandbox.label}
        sandboxes={runningLimit(run.error)}
        pending={run.isPending}
        onFreed={() => run.mutate("resume")}
        onClose={run.reset}
      />

      <AlertDialog open={confirmDelete} onOpenChange={setConfirmDelete}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Apagar {sandbox.label}?</AlertDialogTitle>
            <AlertDialogDescription>
              As sessões e o workspace desta sandbox serão apagados.{" "}
              {sandbox.saveWip
                ? "As mudanças não commitadas são enviadas antes a um branch do repositório."
                : "Commits e mudanças que você não enviou ao repositório (git push) serão perdidos."}{" "}
              Seu login no Claude Code continua valendo nas outras sandboxes.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancelar</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => run.mutate("delete")}>
              Apagar sandbox
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
