import {
  ChevronRightIcon,
  LogOutIcon,
  MonitorIcon,
  MoonIcon,
  MoreHorizontalIcon,
  PlusIcon,
  SettingsIcon,
  SunIcon,
} from "lucide-react"
import { useMutation } from "@tanstack/react-query"

import { useTheme } from "@/components/theme-provider"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Spinner } from "@/components/ui/spinner"
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupAction,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSkeleton,
  useSidebar,
} from "@/components/ui/sidebar"
import { AlertIcon } from "@/features/alerts/alert-icon"
import { useMe } from "@/features/auth/auth-gate"
import { useProductName } from "@/features/auth/use-product-name"
import { NewSandboxPopover } from "@/features/sandboxes/new-sandbox-popover"
import { proposalsLabel, useProposals } from "@/features/settings/use-proposals"
import { SandboxMenu } from "@/features/sandboxes/sandbox-menu"
import { api, isDemo } from "@/lib/api"
import { isBusy, sandboxStatusText } from "@/lib/sandbox-state"
import { formatRelative } from "@/lib/session-status"
import { cn } from "@/lib/utils"
import { canOpenSessions, type SandboxView, type SessionView } from "./model"
import { NewSessionPopover } from "./new-session-popover"
import { StatusIcon, UnseenMark } from "./status-icon"

interface AppSidebarProps {
  sandboxes: SandboxView[]
  loading: boolean
  now: Date
  selectedKey: string | null
  onSelect: (session: SessionView) => void
  onCreated: (sandboxId: string, name: string) => void
  onOpenSettings: () => void
  settingsActive: boolean
}

export function AppSidebar(props: AppSidebarProps) {
  const { sandboxes, loading, now, selectedKey, settingsActive } = props
  const { setOpenMobile } = useSidebar()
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
  const productName = useProductName()
  const proposals = useProposals().data?.length ?? 0
  return (
    <Sidebar>
      <SidebarHeader className="gap-3 px-4 pt-3 pb-2">
        <div className="flex items-center gap-2">
          <span className="truncate text-sm font-semibold">{productName}</span>
          {isDemo && <Badge variant="outline">demonstração</Badge>}
        </div>
        <NewSandboxPopover />
      </SidebarHeader>

      <SidebarContent>
        {loading && <SidebarSkeleton />}
        {!loading && sandboxes.length === 0 && (
          <p className="px-4 py-2 text-xs text-muted-foreground">Nenhuma sandbox ainda. Crie a primeira acima.</p>
        )}
        {sandboxes.map((sbx) => (
          <SandboxGroup
            key={sbx.id}
            sandbox={sbx}
            now={now}
            selectedKey={selectedKey}
            onSelect={onSelect}
            onCreated={onCreated}
          />
        ))}
      </SidebarContent>

      <SidebarFooter className="gap-2 px-4 pb-3">
        <SidebarMenu>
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

function SandboxGroup({
  sandbox,
  now,
  selectedKey,
  onSelect,
  onCreated,
}: {
  sandbox: SandboxView
  now: Date
  selectedKey: string | null
  onSelect: (session: SessionView) => void
  onCreated: (sandboxId: string, name: string) => void
}) {
  const me = useMe()
  const status = sandboxStatusText(sandbox.state, sandbox.connected)
  const open = canOpenSessions(sandbox)
  return (
    <Collapsible defaultOpen className="group/collapsible">
      <SidebarGroup className="py-1">
        <SidebarGroupLabel
          render={<CollapsibleTrigger />}
          className="gap-1.5 pr-14 text-xs text-sidebar-foreground pointer-coarse:h-11 pointer-coarse:pr-24"
          title={`${sandbox.label} (${sandbox.id})`}
        >
          <ChevronRightIcon className="transition-transform duration-150 group-data-[open]/collapsible:rotate-90" />
          <span className={cn("truncate", sandbox.label === sandbox.id && "font-mono")}>{sandbox.label}</span>
          {status ? (
            <span className="flex shrink-0 items-center gap-1 font-sans text-muted-foreground">
              {(isBusy(sandbox.state) || status === "conectando") && <Spinner className="size-3" />}
              {status}
            </span>
          ) : (
            <span className="ml-1 font-sans text-muted-foreground">{sandbox.sessions.length}</span>
          )}
        </SidebarGroupLabel>
        <SandboxMenu
          sandbox={sandbox}
          mine={!sandbox.ownerId || sandbox.ownerId === me.id}
          trigger={
            <SidebarGroupAction
              aria-label={`Ações de ${sandbox.label}`}
              title="Ações da sandbox"
              className="top-2.5 right-9 pointer-coarse:top-4 pointer-coarse:right-14 pointer-coarse:after:-inset-3 pointer-coarse:after:block!"
            >
              <MoreHorizontalIcon />
            </SidebarGroupAction>
          }
        />
        {open && (
          <NewSessionPopover
            sandboxId={sandbox.id}
            onCreated={onCreated}
            trigger={
              <SidebarGroupAction
                aria-label={`Nova sessão em ${sandbox.label}`}
                title="Nova sessão"
                className="top-2.5 pointer-coarse:top-4 pointer-coarse:after:-inset-3 pointer-coarse:after:block!"
              >
                <PlusIcon />
              </SidebarGroupAction>
            }
          />
        )}
        <CollapsibleContent>
          <SidebarGroupContent>
            <SidebarMenu>
              {sandbox.state === "failed" && sandbox.lastError && (
                <p className="px-2 py-1 text-xs break-words text-destructive">{sandbox.lastError}</p>
              )}
              {open && sandbox.sessions.length === 0 && (
                <p className="px-2 py-1 text-xs text-muted-foreground">Nenhuma sessão. Use + para criar.</p>
              )}
              {sandbox.sessions.map((s) => (
                <SidebarMenuItem key={s.key}>
                  <SidebarMenuButton
                    isActive={s.key === selectedKey}
                    onClick={() => onSelect(s)}
                    className="pointer-coarse:h-11"
                  >
                    {s.alert ? <AlertIcon kind={s.alert.kind} /> : <StatusIcon status={s.status} />}
                    <span
                      className="truncate font-mono"
                      title={s.background ? `${s.label} (em segundo plano)` : s.label}
                    >
                      {s.label}
                    </span>
                    <span className="ml-auto flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground">
                      {s.unseen && !s.alert && <UnseenMark />}
                      {formatRelative(s.alert?.at ?? s.lastActivity, now)}
                    </span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              ))}
            </SidebarMenu>
          </SidebarGroupContent>
        </CollapsibleContent>
      </SidebarGroup>
    </Collapsible>
  )
}

function SidebarSkeleton() {
  return (
    <SidebarGroup>
      <SidebarMenu>
        {Array.from({ length: 4 }, (_, i) => (
          <SidebarMenuItem key={i}>
            <SidebarMenuSkeleton showIcon />
          </SidebarMenuItem>
        ))}
      </SidebarMenu>
    </SidebarGroup>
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
          {me.role === "admin" ? " · admin" : ""}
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
