import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ClockIcon, PinIcon, PinOffIcon, ScalingIcon } from "lucide-react"
import { toast } from "sonner"

import {
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
} from "@/components/ui/dropdown-menu"
import { api, type SandboxKeeping } from "@/lib/api"
import { DAY, formatDuration, HOUR } from "@/lib/duration"
import { BLUEPRINT_SIZE, sizeOptions } from "@/lib/lifecycle"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import type { SandboxView } from "../sessions/model"

const KEEP_ON = [HOUR, 2 * HOUR, 4 * HOUR, 8 * HOUR, DAY, 3 * DAY, 7 * DAY]

/**
 * O que a pessoa decide sobre a vida da sandbox: manter ligada, fixar e trocar o
 * tamanho. Só aparece o que a política em vigor permite; vive dentro do menu
 * aberto, e por isso lê a política só quando ele abre.
 */
export function KeepingItems({ sandbox }: { sandbox: SandboxView }) {
  const queryClient = useQueryClient()
  const keeps = allows(sandbox, "sandbox:keep")
  const resizes = allows(sandbox, "sandbox:resume") && (sandbox.state === "running" || sandbox.state === "suspended")
  const teamId = sandbox.teamId ?? ""
  const policy = useQuery({
    queryKey: queryKeys.policyOf(teamId),
    queryFn: () => api.getPolicy(teamId),
    enabled: keeps || resizes,
    staleTime: 60_000,
  })
  const save = useMutation({
    mutationFn: (change: SandboxKeeping) => api.keepSandbox(sandbox.id, change),
    onSuccess: (_, { size }) => {
      if (size !== undefined && sandbox.state === "running") {
        toast.success("Tamanho trocado", { description: "Vale quando a sandbox for suspensa e retomada." })
      }
      return queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes })
    },
    onError: toastError("Não foi possível mudar a sandbox"),
  })

  if (!policy.data) {
    return null
  }
  const { keepOnMax, pinnedPerUser, sizes } = policy.data
  const max = keepOnMax.value
  const kept = sandbox.lifecycle?.awake === "kept"
  const showsKeepOn = keeps && sandbox.state === "running" && max > 0
  const showsPin = keeps && (sandbox.pinned || pinnedPerUser.value > 0)
  const showsSizes = resizes && sizes.value.length > 0
  if (!showsKeepOn && !showsPin && !showsSizes) {
    return null
  }
  return (
    <>
      <DropdownMenuSeparator />
      <DropdownMenuGroup>
        {showsKeepOn && (
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <ClockIcon />
              Manter ligada
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              <DropdownMenuGroup>
                <DropdownMenuLabel className="text-xs font-normal text-muted-foreground">
                  Mesmo sem uso, por
                </DropdownMenuLabel>
                {[...new Set([...KEEP_ON.filter((s) => s < max), max])].map((seconds) => (
                  <DropdownMenuItem key={seconds} onClick={() => save.mutate({ keepOnSeconds: seconds })}>
                    {formatDuration(seconds)}
                  </DropdownMenuItem>
                ))}
              </DropdownMenuGroup>
              {kept && (
                <>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem onClick={() => save.mutate({ keepOnSeconds: 0 })}>
                    Voltar a suspender sem uso
                  </DropdownMenuItem>
                </>
              )}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        )}
        {showsPin && (
          <DropdownMenuItem onClick={() => save.mutate({ pinned: !sandbox.pinned })}>
            {sandbox.pinned ? <PinOffIcon /> : <PinIcon />}
            {sandbox.pinned ? "Soltar" : "Fixar para não ser apagada"}
          </DropdownMenuItem>
        )}
        {showsSizes && (
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <ScalingIcon />
              Tamanho
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              <DropdownMenuRadioGroup
                value={sandbox.size || BLUEPRINT_SIZE}
                onValueChange={(v: string) => save.mutate({ size: v === BLUEPRINT_SIZE ? "" : v })}
              >
                <DropdownMenuLabel className="text-xs font-normal text-muted-foreground">
                  Vale ao retomar
                </DropdownMenuLabel>
                {sizeOptions(sizes.value).map((o) => (
                  <DropdownMenuRadioItem key={o.value} value={o.value} closeOnClick>
                    {o.label}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        )}
      </DropdownMenuGroup>
    </>
  )
}
