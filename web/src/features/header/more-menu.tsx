import { useRef, type ReactNode, type RefObject } from "react"
import {
  BellIcon,
  VideoIcon,
  CodeXmlIcon,
  EllipsisIcon,
  FileDiffIcon,
  GitPullRequestIcon,
  KeyboardIcon,
  LayoutListIcon,
  PaperclipIcon,
  UserRoundPlusIcon,
} from "lucide-react"

import { Button } from "@/components/ui/button"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { useConnections } from "@/features/connections/use-connections"
import { repoProvider, SCM } from "@/lib/scm"
import type { HeaderAction } from "./header-space"
import { WaitingBadge, waitingLabel, waitingTotal, type Waiting } from "./waiting-badge"

/** Ações que não couberam no cabeçalho, na mesma ordem de uso. */
export function MoreMenu({
  trigger,
  actions,
  waiting,
  repoUrl,
  onAction,
}: {
  trigger: RefObject<HTMLButtonElement | null>
  actions: HeaderAction[]
  waiting: Waiting
  repoUrl: string
  onAction: (action: HeaderAction) => void
}) {
  // Quem abre um painel leva o foco para ele; o painel o devolve a este botão.
  const chosen = useRef<HeaderAction | null>(null)
  const { short } = SCM[repoProvider(repoUrl, useConnections().data)]
  // Com o sino no menu, é este botão que mostra que alguém espera.
  const total = waitingTotal(waiting)
  const alerts = actions.includes("alerts") ? total : 0
  const items: Record<HeaderAction, ReactNode> = {
    alerts: (
      <>
        <BellIcon />
        Alertas {total > 0 && <span className="ml-auto text-xs text-muted-foreground">{waitingLabel(waiting)}</span>}
      </>
    ),
    changes: (
      <>
        <FileDiffIcon />
        Mudanças
      </>
    ),
    overview: (
      <>
        <LayoutListIcon />
        Voltar à visão geral
      </>
    ),
    attach: (
      <>
        <PaperclipIcon />
        Anexar arquivo
      </>
    ),
    "merge-request": (
      <>
        <GitPullRequestIcon />
        Abrir {short}
      </>
    ),
    share: (
      <>
        <UserRoundPlusIcon />
        Compartilhar
      </>
    ),
    record: (
      <>
        <VideoIcon />
        Gravar a sessão
      </>
    ),
    editor: (
      <>
        <CodeXmlIcon />
        Abrir no editor
      </>
    ),
    shortcuts: (
      <>
        <KeyboardIcon />
        Atalhos de teclado
      </>
    ),
  }
  return (
    <DropdownMenu onOpenChange={(open) => open && (chosen.current = null)}>
      <DropdownMenuTrigger
        ref={trigger}
        render={
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={alerts > 0 ? `Mais ações: ${waitingLabel(waiting)}` : "Mais ações"}
            className="relative text-muted-foreground pointer-coarse:size-11"
          >
            <EllipsisIcon />
            <WaitingBadge count={alerts} />
          </Button>
        }
      />
      <DropdownMenuContent
        align="end"
        className="w-auto min-w-52"
        finalFocus={() => chosen.current === null || chosen.current === "attach"}
      >
        {actions.map((action) => (
          <DropdownMenuItem
            key={action}
            className="pointer-coarse:min-h-11"
            onClick={() => {
              chosen.current = action
              onAction(action)
            }}
          >
            {items[action]}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
