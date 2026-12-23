import { useId } from "react"
import { ChevronDownIcon, FileDiffIcon, PaperclipIcon } from "lucide-react"

import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Switch } from "@/components/ui/switch"
import { useMe } from "@/features/auth/auth-gate"
import type { SessionShare, SharePart, SharingPolicy } from "@/lib/api"
import { useShareAccess } from "./use-sharing"

/** O que cada parte mostra, dito a quem liga. */
const PARTS: { part: SharePart; label: string; help: string }[] = [
  {
    part: "changes",
    label: "Mudanças",
    help: "Os commits e os diffs da sandbox inteira, também os das outras sessões, com o que não foi commitado. Um arquivo novo fora do .gitignore, como um .env, aparece com as senhas dele.",
  },
  {
    part: "attachments",
    label: "Anexos",
    help: "Tudo o que você enviou e enviar nesta sessão, para baixar. Um programa da sandbox também pode pôr arquivos ali. Confira se há senhas ou chaves: o que já foi baixado não volta.",
  },
]

interface ShareAccessProps {
  sandboxId: string
  session: string
  /** Quem passa a ver, como o texto o chama. */
  name: string
  shares: SessionShare[]
  /** Os convites são os de um time inteiro. */
  teamId?: string
  policy: SharingPolicy
  /** A sandbox não sabe mostrar os anexos. */
  attachmentsOutdated: boolean
}

const OUTDATED = "Esta sandbox é de antes deste recurso e não mostra anexos. Para mostrá-los, abra outra sandbox."

/** O que um convite mostra além da tela, e as chaves que o mudam. */
export function ShareAccess({
  sandboxId,
  session,
  name,
  shares,
  teamId,
  policy,
  attachmentsOutdated,
}: ShareAccessProps) {
  const id = useId()
  const change = useShareAccess(sandboxId, session)
  const offered = policy.watch.value ? PARTS.filter(({ part }) => policy[part].value) : []
  if (offered.length === 0) {
    return null
  }
  const title = offered
    .map(({ label }) => label)
    .join(" e ")
    .replace("e Anexos", "e anexos")
  return (
    <Collapsible className="basis-full">
      <CollapsibleTrigger
        aria-label={`${title} para ${name}: ${stateText(shares, offered)}`}
        className="group -mx-2 flex min-h-8 w-[calc(100%+1rem)] items-center gap-2 rounded-md px-2 text-left text-xs outline-hidden transition-colors duration-150 hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset pointer-coarse:min-h-11"
      >
        <span className="flex-1">{title}</span>
        <span className="text-muted-foreground">{stateText(shares, offered)}</span>
        <ChevronDownIcon
          aria-hidden
          className="size-3.5 shrink-0 text-muted-foreground transition-transform duration-150 group-data-panel-open:rotate-180 motion-reduce:transition-none"
        />
      </CollapsibleTrigger>
      <CollapsibleContent className="flex flex-col gap-3 pt-2 pb-3">
        {offered.map(({ part, label, help }) => {
          const Icon = part === "changes" ? FileDiffIcon : PaperclipIcon
          const checked = shares.every((s) => s[part])
          const outdated = part === "attachments" && attachmentsOutdated
          return (
            <Field key={part} orientation="horizontal">
              <FieldContent>
                <FieldLabel htmlFor={`${id}-${part}`}>
                  <Icon aria-hidden className="size-4 text-muted-foreground" />
                  {label}
                </FieldLabel>
                <FieldDescription id={`${id}-${part}-help`} className="text-xs">
                  {outdated ? OUTDATED : help}
                </FieldDescription>
              </FieldContent>
              <Switch
                id={`${id}-${part}`}
                aria-label={`${label} para ${name}`}
                aria-describedby={`${id}-${part}-help`}
                checked={checked}
                disabled={change.isPending || (outdated && !checked)}
                onCheckedChange={(on) =>
                  change.mutate({ ...(teamId ? { teamId } : { shareId: shares[0].id }), [part]: on })
                }
              />
            </Field>
          )
        })}
      </CollapsibleContent>
    </Collapsible>
  )
}

/** O que estes convites mostram, em palavras. */
function stateText(shares: SessionShare[], offered: typeof PARTS): string {
  const many = shares.length > 1
  const seen = offered.filter(({ part }) => shares.some((s) => s[part]))
  if (seen.length === 0) return many ? "ninguém vê" : "não vê"
  if (seen.some(({ part }) => !shares.every((s) => s[part]))) return "alguns veem"
  if (seen.length < offered.length) return `só ${seen[0].label.toLowerCase()}`
  const verb = many ? "todos veem" : "vê"
  return offered.length === 1 ? verb : `${verb} os dois`
}

/** O mesmo, de uma vez para todos os que vieram pelo convite a um time. */
export function TeamAccess({
  teamIds,
  shares,
  ...rest
}: Omit<ShareAccessProps, "name" | "teamId"> & { teamIds: string[] }) {
  const me = useMe()
  const teams = me.teams.filter((t) => teamIds.length === 0 || teamIds.includes(t.id))
  return teams.map((team) => {
    const group = shares.filter((s) => !s.byName && s.teamId === team.id)
    if (group.length < 2) {
      return null
    }
    return (
      <div key={team.id} className="border-b border-border pb-1">
        <p className="truncate pt-1 text-sm">Todos do time {team.name}</p>
        <ShareAccess {...rest} name={`todos do time ${team.name}`} shares={group} teamId={team.id} />
      </div>
    )
  })
}
