import { useState } from "react"
import { useMutation, useQuery } from "@tanstack/react-query"
import { ChevronRightIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, type ProfileItem } from "@/lib/api"
import { playbookText } from "@/lib/playbooks"
import { formatSize, savedBy } from "@/lib/profiles"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { LoadError } from "../load-error"
import { FileViewer } from "./file-viewer"
import { useRefreshProfiles } from "./use-refresh-profiles"

/** As versões guardadas de um item: ver o conteúdo de cada uma e voltar a ela. */
export function ItemHistory({ item, canEdit }: { item: ProfileItem; canEdit: boolean }) {
  const [open, setOpen] = useState(false)
  const versions = useQuery({
    queryKey: queryKeys.profileVersions(item.id),
    queryFn: () => api.listProfileVersions(item.id),
    enabled: open,
  })
  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <Trigger>Histórico</Trigger>
      <CollapsibleContent className="pl-6">
        {versions.isLoading && <Skeleton className="h-11 w-full" />}
        {versions.isError && (
          <LoadError what="o histórico" error={versions.error} onRetry={() => void versions.refetch()} />
        )}
        <ul className="flex flex-col divide-y divide-border border-y border-border empty:hidden">
          {versions.data?.map((v) => (
            <VersionRow key={v.version} item={item} version={v} canEdit={canEdit} />
          ))}
        </ul>
      </CollapsibleContent>
    </Collapsible>
  )
}

function VersionRow({
  item,
  version,
  canEdit,
}: {
  item: ProfileItem
  version: Pick<ProfileItem, "version" | "authorName" | "savedAt" | "hash" | "size">
  canEdit: boolean
}) {
  const [open, setOpen] = useState(false)
  const refresh = useRefreshProfiles()
  const content = useQuery({
    queryKey: queryKeys.profileItem(item.id, version.version),
    queryFn: () => api.getProfileItem(item.id, version.version),
    enabled: open,
  })
  const restore = useMutation({
    mutationFn: () => api.restoreProfileItem(item.id, version.version),
    onSuccess: async (saved) => {
      await refresh()
      toast.success(`Conteúdo da versão ${version.version} em vigor`, {
        description: `Ele agora é a versão ${saved.version}.`,
      })
    },
    onError: toastError("Não foi possível voltar a essa versão"),
  })
  const current = version.version === item.version
  return (
    <li>
      <Collapsible open={open} onOpenChange={setOpen}>
        <Trigger>
          <span className="inline-block first-letter:uppercase">{savedBy(version)}</span>
          <span className="font-normal">
            {" · "}
            {formatSize(version.size)}
            {current && " · em vigor"}
          </span>
        </Trigger>
        <CollapsibleContent className="flex flex-col items-start gap-3 pb-3 pl-6">
          {content.isLoading && <Skeleton className="h-16 w-full" />}
          {content.isError && (
            <LoadError what="a versão" error={content.error} onRetry={() => void content.refetch()} />
          )}
          {content.data && <FileViewer files={filesOf(content.data)} />}
          <p className="font-mono text-xs break-all text-muted-foreground">sha256 {version.hash}</p>
          {canEdit && !current && (
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={restore.isPending}
              onClick={() => restore.mutate()}
            >
              {restore.isPending && <Spinner data-icon="inline-start" />}
              Voltar a esta versão
            </Button>
          )}
        </CollapsibleContent>
      </Collapsible>
    </li>
  )
}

/** Um playbook vem inteiro, em vez de em arquivos. */
const filesOf = (item: ProfileItem): Record<string, string> =>
  item.playbook ? { [item.playbook.name]: playbookText(item.playbook) } : (item.files ?? {})

function Trigger({ children }: { children: React.ReactNode }) {
  return (
    <CollapsibleTrigger className="group flex min-h-8 w-full items-center gap-2 rounded-md text-left text-xs text-muted-foreground outline-none hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:min-h-11">
      <ChevronRightIcon
        aria-hidden
        className="size-4 shrink-0 transition-transform group-data-panel-open:rotate-90 motion-reduce:transition-none"
      />
      <span>{children}</span>
    </CollapsibleTrigger>
  )
}
