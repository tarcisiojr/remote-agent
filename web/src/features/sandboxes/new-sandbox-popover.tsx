import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Spinner } from "@/components/ui/spinner"
import { AccountField, RepoBlocked } from "@/features/connections/account-field"
import { RepoUrlInput } from "@/features/connections/repo-search"
import { useAccountChoice, useMyTeamAccounts } from "@/features/connections/use-connections"
import { PlaybookPromptField } from "@/features/playbooks/playbook-prompt-field"
import { usePlaybookPrompt } from "@/features/playbooks/use-playbooks"
import { useSuggestion } from "@/features/playbooks/use-suggestion"
import { TeamField } from "@/features/teams/team-field"
import { api, type Playbook } from "@/lib/api"
import { AUTO_BLUEPRINT } from "@/lib/blueprint-choice"
import { validateRepoUrl } from "@/lib/repo-url"
import { BLUEPRINT_SIZE } from "@/lib/lifecycle"
import { queryKeys } from "@/lib/query-keys"
import { runningLimit } from "@/lib/running-limit"
import { toastError } from "@/lib/toast-error"
import { cn } from "@/lib/utils"
import { BlueprintField, SizeField, TeamBudgetNote, useSizeChoice } from "./creation-fields"
import { RunningLimitNote } from "./running-limit"

/**
 * Cria uma sandbox a partir de um blueprint. Inline num popover: tudo é
 * opcional, e o blueprint começa na escolha automática.
 */
export function NewSandboxPopover({ onCreated }: { onCreated?: (id: string) => void }) {
  const [open, setOpen] = useState(false)
  const [blueprint, setBlueprint] = useState(AUTO_BLUEPRINT)
  const [title, setTitle] = useState("")
  const [repoUrl, setRepoUrl] = useState("")
  const [repoTouched, setRepoTouched] = useState(false)
  const [branch, setBranch] = useState("")
  const [saveWip, setSaveWip] = useState(false)
  const [teamId, setTeamId] = useState("")
  const queryClient = useQueryClient()
  const playbook = usePlaybookPrompt(teamId, open)
  const blueprints = useQuery({ queryKey: queryKeys.blueprints, queryFn: () => api.listBlueprints(), enabled: open })
  const suggestRepo = useSuggestion(repoUrl, "", setRepoUrl)
  const suggestBlueprint = useSuggestion(blueprint, AUTO_BLUEPRINT, setBlueprint)
  const suggest = (p?: Playbook) => {
    suggestRepo(p?.repoUrl)
    suggestBlueprint(blueprints.data?.find((b) => b.id === p?.blueprint && !b.blocked)?.id)
  }
  const size = useSizeChoice(teamId, open)
  const repoError = validateRepoUrl(repoUrl.trim())
  const account = useAccountChoice(repoUrl.trim(), "", teamId)
  // A do time só vale na sandbox posta nele, e esse campo vem depois do repositório.
  const ofTeams = useMyTeamAccounts(open && account.missing && teamId === "", repoUrl.trim())
  const shownRepoError = repoTouched ? repoError : null

  const create = useMutation({
    mutationFn: () =>
      api.createSandbox({
        title: title.trim() || undefined,
        blueprint,
        repoUrl: repoUrl.trim() || undefined,
        branch: branch.trim() || undefined,
        saveWip: (repoUrl.trim() !== "" && saveWip) || undefined,
        connectionId: account.picked,
        teamId: teamId || undefined,
        size: size.requested,
        ...playbook.request,
      }),
    onSuccess: async (sbx) => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes })
      toast.success(`Criando ${sbx.id}`, { description: "A sandbox aparece na lista assim que estiver pronta." })
      setOpen(false)
      suggest()
      setTitle("")
      setRepoUrl("")
      setRepoTouched(false)
      setBranch("")
      setSaveWip(false)
      size.setSize(BLUEPRINT_SIZE)
      playbook.reset()
      onCreated?.(sbx.id)
    },
    onError: (err: Error) => {
      if (!runningLimit(err)) {
        toastError("Não foi possível criar a sandbox")(err)
      }
    },
  })
  const running = runningLimit(create.error)

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next)
        if (!next) create.reset()
      }}
    >
      <PopoverTrigger
        render={
          <Button size="sm" variant="outline" className="w-full justify-start pointer-coarse:h-11">
            <PlusIcon data-icon="inline-start" />
            Nova sandbox
          </Button>
        }
      />
      <PopoverContent
        aria-label="Nova sandbox"
        align="start"
        className={cn("max-w-[calc(100vw-1rem)]", playbook.chosen ? "w-[28rem]" : "w-80")}
      >
        <form
          onSubmit={(e) => {
            e.preventDefault()
            if (playbook.ready && !repoError && !account.undecided && !account.blocked) {
              create.mutate()
            }
          }}
        >
          <FieldGroup>
            <Field>
              <FieldLabel htmlFor="new-sandbox-title">Do que se trata</FieldLabel>
              <Input
                id="new-sandbox-title"
                placeholder="Corrigir o login"
                maxLength={80}
                value={title}
                onChange={(e) => setTitle(e.target.value)}
              />
              <FieldDescription>
                Opcional. Em branco, o agente dá um título quando entender o trabalho.
              </FieldDescription>
            </Field>
            <PlaybookPromptField
              prompt={playbook}
              note="Fica guardado até a primeira sessão, que começa com ele."
              onChosen={suggest}
            />
            <BlueprintField id="new-sandbox-blueprint" value={blueprint} onChange={setBlueprint} />
            <Field data-invalid={shownRepoError ? true : undefined}>
              <FieldLabel htmlFor="new-sandbox-repo">Repositório</FieldLabel>
              <RepoUrlInput
                id="new-sandbox-repo"
                placeholder="https://gitlab.com/grupo/projeto.git"
                value={repoUrl}
                onChange={setRepoUrl}
                teamId={teamId}
                onBlur={() => setRepoTouched(true)}
                aria-invalid={shownRepoError ? true : undefined}
              />
              {shownRepoError ? (
                <FieldError>{shownRepoError}</FieldError>
              ) : account.blocked ? (
                <RepoBlocked reason={account.blocked} />
              ) : (
                <FieldDescription>
                  {account.missing
                    ? ofTeams.length > 0 && teamId === ""
                      ? `Você não tem conta de código neste servidor. Para usar a do time ${ofTeams.join(" ou ")}, escolha-o em “Quem vê”.`
                      : "Nenhuma conta de código conectada neste servidor: só dá para clonar repositório público."
                    : account.candidates.some((c) => c.teamId)
                      ? "Opcional. É clonado em ~/workspace com a conta de código abaixo."
                      : "Opcional. É clonado em ~/workspace com a sua conta de código."}
                </FieldDescription>
              )}
            </Field>
            <AccountField id="new-sandbox-account" choice={account} />
            <Field>
              <FieldLabel htmlFor="new-sandbox-branch">Branch</FieldLabel>
              <Input
                id="new-sandbox-branch"
                placeholder="main"
                className="font-mono"
                value={branch}
                onChange={(e) => setBranch(e.target.value)}
              />
            </Field>
            {repoUrl.trim() !== "" && (
              <Field orientation="horizontal">
                <Checkbox
                  id="new-sandbox-wip"
                  checked={saveWip}
                  onCheckedChange={setSaveWip}
                  aria-describedby="new-sandbox-wip-help"
                />
                <FieldContent>
                  <FieldLabel htmlFor="new-sandbox-wip">Enviar trabalho não commitado ao parar</FieldLabel>
                  <FieldDescription id="new-sandbox-wip-help">
                    Vai para um branch do repositório, inclusive arquivos novos. Evite em repositórios públicos.
                  </FieldDescription>
                </FieldContent>
              </Field>
            )}
            <TeamField
              id="new-sandbox-team"
              help="O time vê que ela existe, e os maintainers podem suspender e apagar. O terminal continua só seu."
              risk="Neste time, eles também retomam a sandbox."
              value={teamId}
              onChange={(next) => {
                // O playbook de um time não acompanha a sandbox para outro.
                if (playbook.chosen?.level === "team") {
                  playbook.reset()
                  suggest()
                }
                setTeamId(next)
              }}
            />
            <TeamBudgetNote budget={size.budget} personal />
            <SizeField id="new-sandbox-size" choice={size} />
            {running && <RunningLimitNote limit={running} pending={create.isPending} onFreed={() => create.mutate()} />}
            <Button
              type="submit"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={!playbook.ready || !!repoError || account.undecided || !!account.blocked || create.isPending}
            >
              {create.isPending && <Spinner data-icon="inline-start" />}
              Criar sandbox
            </Button>
          </FieldGroup>
        </form>
      </PopoverContent>
    </Popover>
  )
}
