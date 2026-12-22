import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Spinner } from "@/components/ui/spinner"
import { AccountField, RepoBlocked } from "@/features/connections/account-field"
import { RepoUrlInput } from "@/features/connections/repo-search"
import { useAccountChoice, useMyTeamAccounts } from "@/features/connections/use-connections"
import { TeamField } from "@/features/teams/team-field"
import { api } from "@/lib/api"
import { AUTO_BLUEPRINT, blueprintItems, describeBlueprint } from "@/lib/blueprint-choice"
import { validateRepoUrl } from "@/lib/repo-url"
import { BLUEPRINT_SIZE, sizeOptions } from "@/lib/lifecycle"
import { queryKeys } from "@/lib/query-keys"
import { runningLimit } from "@/lib/running-limit"
import { toastError } from "@/lib/toast-error"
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
  const [chosenSize, setSize] = useState(BLUEPRINT_SIZE)
  const queryClient = useQueryClient()
  const blueprints = useQuery({ queryKey: queryKeys.blueprints, queryFn: () => api.listBlueprints(), enabled: open })
  const policy = useQuery({
    queryKey: queryKeys.policyOf(teamId),
    queryFn: () => api.getPolicy(teamId),
    enabled: open,
    staleTime: 60_000,
  })
  const sizes = policy.data?.sizes.value ?? []
  // Trocar de time pode tirar da lista o que já estava escolhido.
  const size = sizes.some((s) => s.name === chosenSize) ? chosenSize : BLUEPRINT_SIZE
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
        size: size === BLUEPRINT_SIZE ? undefined : size,
      }),
    onSuccess: async (sbx) => {
      await queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes })
      toast.success(`Criando ${sbx.id}`, { description: "A sandbox aparece na lista assim que estiver pronta." })
      setOpen(false)
      setTitle("")
      setRepoUrl("")
      setRepoTouched(false)
      setBranch("")
      setSaveWip(false)
      setSize(BLUEPRINT_SIZE)
      onCreated?.(sbx.id)
    },
    onError: (err: Error) => {
      if (!runningLimit(err)) {
        toastError("Não foi possível criar a sandbox")(err)
      }
    },
  })
  const running = runningLimit(create.error)

  const items = blueprintItems(blueprints.data)
  const description = describeBlueprint(blueprint, blueprints.data)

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
      <PopoverContent aria-label="Nova sandbox" align="start" className="w-80">
        <form
          onSubmit={(e) => {
            e.preventDefault()
            if (!repoError && !account.undecided && !account.blocked) {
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
            <Field>
              <FieldLabel htmlFor="new-sandbox-blueprint">Blueprint</FieldLabel>
              <OptionSelect
                id="new-sandbox-blueprint"
                options={items}
                value={blueprint}
                onChange={setBlueprint}
                placeholder={blueprints.isPending ? "Carregando…" : "Escolha um blueprint"}
              />
              {blueprints.isError && (
                <FieldError>Não foi possível carregar os blueprints: {blueprints.error.message}</FieldError>
              )}
              {description && <FieldDescription>{description}</FieldDescription>}
            </Field>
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
              onChange={setTeamId}
            />
            {sizes.length > 0 && (
              <Field>
                <FieldLabel htmlFor="new-sandbox-size">Tamanho</FieldLabel>
                <OptionSelect id="new-sandbox-size" options={sizeOptions(sizes)} value={size} onChange={setSize} />
              </Field>
            )}
            {running && (
              <RunningLimitNote sandboxes={running} pending={create.isPending} onFreed={() => create.mutate()} />
            )}
            <Button
              type="submit"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={!!repoError || account.undecided || !!account.blocked || create.isPending}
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
