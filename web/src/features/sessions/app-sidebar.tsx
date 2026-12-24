import { useEffect } from "react"
import { LogOutIcon, MonitorIcon, MoonIcon, SettingsIcon, SunIcon } from "lucide-react"
import { useMutation } from "@tanstack/react-query"

import { Brand } from "@/components/brand"
import { useTheme } from "@/components/theme-provider"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import {
  Sidebar,
  SidebarFooter,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  useSidebar,
} from "@/components/ui/sidebar"
import { useMe } from "@/features/auth/auth-gate"
import { useProductName } from "@/features/auth/use-product-name"
import { NewSandboxPopover } from "@/features/sandboxes/new-sandbox-popover"
import { ReceivedHandoffs } from "@/features/handoff/received-handoffs"
import { SplitsLink } from "@/features/splits/splits-link"
import { SharedWithMe } from "@/features/sharing/shared-with-me"
import { proposalsLabel, useProposals } from "@/features/settings/use-proposals"
import { api, isDemo } from "@/lib/api"
import { allows } from "@/lib/permissions"
import type { SandboxView, SessionView } from "./model"
import { SandboxList } from "./sandbox-list"

interface AppSidebarProps {
  sandboxes: SandboxView[]
  loading: boolean
  now: Date
  selectedKey: string | null
  onSelect: (session: SessionView) => void
  onCreated: (sandboxId: string, name: string) => void
  /** A sessão foi encerrada pela lista. */
  onEnded: (session: SessionView) => void
  onOpenSettings: () => void
  settingsActive: boolean
  onOpenSplits: () => void
  splitsActive: boolean
  /** Convite que a pessoa está acompanhando. */
  watching?: string | null
  onWatch: (shareId: string) => void
  /** Abre um trabalho que outra pessoa quer passar. */
  onReceive: (handoffId: string) => void
  /** Sandbox a mostrar na lista, com o foco nela; `onRevealed` avisa que foi feito. */
  reveal?: string | null
  onRevealed?: () => void
}

export function AppSidebar(props: AppSidebarProps) {
  const { sandboxes, loading, now, selectedKey, settingsActive, reveal = null, onRevealed } = props
  const { isMobile, setOpen, setOpenMobile } = useSidebar()
  useEffect(() => {
    if (reveal) {
      ;(isMobile ? setOpenMobile : setOpen)(true)
    }
  }, [reveal, isMobile, setOpen, setOpenMobile])
  // No celular a barra cobre a tela: escolher algo nela também a fecha.
  const closing =
    <A extends unknown[]>(action: (...args: A) => void) =>
    (...args: A) => {
      setOpenMobile(false)
      action(...args)
    }
  const onSelect = closing(props.onSelect)
  const onCreated = closing(props.onCreated)
  const onOpenSettings = closing(props.onOpenSettings)
  const me = useMe()
  const productName = useProductName()
  const proposals = useProposals().data?.length ?? 0
  return (
    <Sidebar>
      <SidebarHeader className="gap-3 px-4 pt-3 pb-2">
        <div className="flex items-center gap-2 text-sm">
          <Brand name={productName} markClassName="-ml-[3px]" />
          {isDemo && (
            <Badge variant="outline" title="Dados de demonstração">
              demo
            </Badge>
          )}
        </div>
        {allows(me, "agents:use") && <NewSandboxPopover />}
      </SidebarHeader>

      <SandboxList
        sandboxes={sandboxes}
        loading={loading}
        now={now}
        selectedKey={selectedKey}
        onSelect={onSelect}
        onCreated={onCreated}
        onEnded={props.onEnded}
        reveal={reveal}
        onRevealed={onRevealed}
      />
      <ReceivedHandoffs now={now} onSelect={closing(props.onReceive)} />
      <SharedWithMe now={now} selected={props.watching ?? null} onSelect={closing(props.onWatch)} />

      <SidebarFooter className="gap-2 px-4 pb-3">
        <SidebarMenu>
          <SplitsLink active={props.splitsActive} onOpen={closing(props.onOpenSplits)} />
          <SidebarMenuItem>
            <SidebarMenuButton isActive={settingsActive} onClick={onOpenSettings} className="pointer-coarse:h-11">
              <SettingsIcon />
              Configurações
              {proposals > 0 && (
                <Badge
                  variant="secondary"
                  className="ml-auto"
                  aria-label={proposalsLabel(proposals)}
                  title={proposalsLabel(proposals)}
                >
                  {proposals}
                </Badge>
              )}
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
        <UserRow />
        <ThemeSwitch />
      </SidebarFooter>
    </Sidebar>
  )
}

function UserRow() {
  const me = useMe()
  const logout = useMutation({
    mutationFn: () => api.logout(),
    onSuccess: ({ logoutUrl }) => window.location.assign(logoutUrl || "/"),
  })
  return (
    <div className="flex items-center gap-2">
      <div className="flex min-w-0 flex-col">
        <span className="truncate text-xs font-medium">{me.name}</span>
        <span className="truncate text-xs text-muted-foreground">
          {me.email}
          {me.role !== "dev" && ` · ${me.role}`}
        </span>
      </div>
      <Button
        variant="ghost"
        size="icon-sm"
        className="ml-auto pointer-coarse:size-11"
        aria-label="Sair"
        title="Sair"
        onClick={() => logout.mutate()}
      >
        <LogOutIcon />
      </Button>
    </div>
  )
}

function ThemeSwitch() {
  const { theme, setTheme } = useTheme()
  return (
    <ToggleGroup
      size="sm"
      value={[theme]}
      onValueChange={(value: string[]) => {
        const next = value[0]
        if (next === "light" || next === "dark" || next === "system") {
          setTheme(next)
        }
      }}
      aria-label="Tema"
    >
      <ToggleGroupItem className="pointer-coarse:size-11" value="light" aria-label="Tema claro" title="Claro">
        <SunIcon />
      </ToggleGroupItem>
      <ToggleGroupItem className="pointer-coarse:size-11" value="system" aria-label="Seguir o sistema" title="Sistema">
        <MonitorIcon />
      </ToggleGroupItem>
      <ToggleGroupItem className="pointer-coarse:size-11" value="dark" aria-label="Tema escuro" title="Escuro">
        <MoonIcon />
      </ToggleGroupItem>
    </ToggleGroup>
  )
}
