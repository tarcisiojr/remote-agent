import { SplitIcon } from "lucide-react"

import { Badge } from "@/components/ui/badge"
import { SidebarMenuButton, SidebarMenuItem } from "@/components/ui/sidebar"
import { splitAsks } from "./model"
import { useSplits } from "./use-splits"

/** A entrada das tarefas divididas na barra lateral, com quantas esperam a pessoa. */
export function SplitsLink({ active, onOpen }: { active: boolean; onOpen: () => void }) {
  const asking = useSplits().data?.filter(splitAsks).length ?? 0
  const label = asking === 1 ? "1 tarefa dividida espera você" : `${asking} tarefas divididas esperam você`
  return (
    <SidebarMenuItem>
      <SidebarMenuButton isActive={active} onClick={onOpen} className="pointer-coarse:h-11">
        <SplitIcon />
        Tarefas divididas
        {asking > 0 && (
          <Badge variant="secondary" className="ml-auto" aria-label={label} title={label}>
            {asking}
          </Badge>
        )}
      </SidebarMenuButton>
    </SidebarMenuItem>
  )
}
