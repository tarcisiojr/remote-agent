import { ChevronRightIcon, MonitorIcon, MoonIcon, PlusIcon, SunIcon } from "lucide-react"

import { useTheme } from "@/components/theme-provider"
import { Badge } from "@/components/ui/badge"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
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
} from "@/components/ui/sidebar"
import { isDemo } from "@/lib/api"
import { formatRelative } from "@/lib/session-status"
import type { SandboxView, SessionView } from "./model"
import { NewSessionPopover } from "./new-session-popover"
import { StatusIcon, UnseenMark } from "./status-icon"

interface AppSidebarProps {
  sandboxes: SandboxView[]
  loading: boolean
  relayError: boolean
  now: Date
  selectedKey: string | null
  onSelect: (session: SessionView) => void
  onCreated: (sandboxId: string, name: string) => void
}

export function AppSidebar(props: AppSidebarProps) {
  const { sandboxes, loading, relayError, now, selectedKey, onSelect, onCreated } = props
  return (
    <Sidebar>
      <SidebarHeader className="flex-row items-center gap-2 px-4 pt-3 pb-1">
        <span className="text-sm font-semibold">Remote Agents</span>
        {isDemo && <Badge variant="outline">demonstração</Badge>}
      </SidebarHeader>

      <SidebarContent>
        {loading && <SidebarSkeleton />}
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

      <SidebarFooter className="flex-row items-center justify-between gap-2 px-4 pb-3">
        <RelayStatus error={relayError} loading={loading} />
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
  return (
    <Collapsible defaultOpen className="group/collapsible">
      <SidebarGroup className="py-1">
        <SidebarGroupLabel
          render={<CollapsibleTrigger />}
          className="gap-1.5 font-mono text-xs text-sidebar-foreground"
        >
          <ChevronRightIcon className="transition-transform duration-150 group-data-[open]/collapsible:rotate-90" />
          {sandbox.id}
          <span className="ml-1 font-sans text-muted-foreground">{sandbox.sessions.length}</span>
        </SidebarGroupLabel>
        <NewSessionPopover
          sandboxId={sandbox.id}
          onCreated={onCreated}
          trigger={
            <SidebarGroupAction
              aria-label={`Nova sessão em ${sandbox.id}`}
              title="Nova sessão"
              className="pointer-coarse:after:-inset-3"
            >
              <PlusIcon />
            </SidebarGroupAction>
          }
        />
        <CollapsibleContent>
          <SidebarGroupContent>
            <SidebarMenu>
              {sandbox.sessions.length === 0 && (
                <p className="px-2 py-1 text-xs text-muted-foreground">Nenhuma sessão. Use + para criar.</p>
              )}
              {sandbox.sessions.map((s) => (
                <SidebarMenuItem key={s.key}>
                  <SidebarMenuButton
                    isActive={s.key === selectedKey}
                    onClick={() => onSelect(s)}
                    className="pointer-coarse:h-11"
                  >
                    <StatusIcon status={s.status} />
                    <span className="truncate font-mono">{s.name}</span>
                    <span className="ml-auto flex shrink-0 items-center gap-1.5 text-xs text-muted-foreground">
                      {s.unseen && <UnseenMark />}
                      {formatRelative(s.lastActivity, now)}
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

function RelayStatus({ error, loading }: { error: boolean; loading: boolean }) {
  if (isDemo) {
    return <span className="text-xs whitespace-nowrap text-muted-foreground">Dados de demonstração</span>
  }
  if (loading) {
    return <span className="text-xs whitespace-nowrap text-muted-foreground">Conectando ao Relay…</span>
  }
  return (
    <span className="flex items-center gap-1.5 text-xs whitespace-nowrap text-muted-foreground">
      <span aria-hidden className={error ? "size-2 rounded-sm bg-destructive" : "size-2 rounded-full bg-success"} />
      {error ? "Relay inacessível" : "Relay conectado"}
    </span>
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
