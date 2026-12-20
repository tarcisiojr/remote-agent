import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Spinner } from "@/components/ui/spinner"
import { api } from "@/lib/api"

/** Valida a URL do repositório (opcional); devolve a mensagem de erro ou null. */
export function validateRepoUrl(url: string): string | null {
  if (url === "") {
    return null
  }
  try {
    const u = new URL(url)
    const parts = u.pathname.split("/").filter(Boolean)
    if (u.protocol !== "https:" || u.username || u.password || parts.length < 2) {
      return "Use a URL HTTPS do projeto, sem usuário ou senha (ex.: https://gitlab.com/grupo/projeto.git)."
    }
    return null
  } catch {
    return "URL inválida."
  }
}

/**
 * Cria uma sandbox a partir de um blueprint. Inline num popover: escolher o
 * blueprint é obrigatório; repositório e branch são opcionais.
 */
export function NewSandboxPopover({ onCreated }: { onCreated?: (id: string) => void }) {
  const [open, setOpen] = useState(false)
  const [blueprint, setBlueprint] = useState<string | null>(null)
  const [title, setTitle] = useState("")
  const [repoUrl, setRepoUrl] = useState("")
  const [repoTouched, setRepoTouched] = useState(false)
  const [branch, setBranch] = useState("")
  const [saveWip, setSaveWip] = useState(false)
  const queryClient = useQueryClient()
  const blueprints = useQuery({ queryKey: ["blueprints"], queryFn: () => api.listBlueprints(), enabled: open })
  const repoError = validateRepoUrl(repoUrl.trim())
  const shownRepoError = repoTouched ? repoError : null
  const chosen = blueprint ?? blueprints.data?.[0]?.id ?? null

  const create = useMutation({
    mutationFn: () =>
      api.createSandbox({
        title: title.trim() || undefined,
        blueprint: chosen ?? "",
        repoUrl: repoUrl.trim() || undefined,
        branch: branch.trim() || undefined,
        saveWip: (repoUrl.trim() !== "" && saveWip) || undefined,
      }),
    onSuccess: async (sbx) => {
      await queryClient.invalidateQueries({ queryKey: ["sandboxes"] })
      toast.success(`Criando ${sbx.id}`, { description: "A sandbox aparece na lista assim que estiver pronta." })
      setOpen(false)
      setTitle("")
      setRepoUrl("")
      setRepoTouched(false)
      setBranch("")
      setSaveWip(false)
      onCreated?.(sbx.id)
    },
    onError: (err) => toast.error("Não foi possível criar a sandbox", { description: err.message }),
  })

  const items = (blueprints.data ?? []).map((b) => ({ value: b.id, label: b.name }))
  const description = blueprints.data?.find((b) => b.id === chosen)?.description

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button size="sm" variant="outline" className="w-full justify-start pointer-coarse:h-11">
            <PlusIcon data-icon="inline-start" />
            Nova sandbox
          </Button>
        }
      />
      <PopoverContent align="start" className="w-80">
        <form
          onSubmit={(e) => {
            e.preventDefault()
            if (chosen && !repoError) {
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
              <Select items={items} value={chosen} onValueChange={(v) => setBlueprint(v as string | null)}>
                <SelectTrigger id="new-sandbox-blueprint" className="w-full">
                  <SelectValue placeholder={blueprints.isPending ? "Carregando…" : "Escolha um blueprint"} />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {items.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
              {blueprints.isError && (
                <FieldError>Não foi possível carregar os blueprints: {blueprints.error.message}</FieldError>
              )}
              {description && <FieldDescription>{description}</FieldDescription>}
            </Field>
            <Field data-invalid={shownRepoError ? true : undefined}>
              <FieldLabel htmlFor="new-sandbox-repo">Repositório</FieldLabel>
              <Input
                id="new-sandbox-repo"
                placeholder="https://gitlab.com/grupo/projeto.git"
                className="font-mono"
                value={repoUrl}
                onChange={(e) => setRepoUrl(e.target.value)}
                onBlur={() => setRepoTouched(true)}
                aria-invalid={shownRepoError ? true : undefined}
              />
              {shownRepoError ? (
                <FieldError>{shownRepoError}</FieldError>
              ) : (
                <FieldDescription>
                  Opcional. É clonado em ~/workspace com a sua conta do GitLab ou do GitHub.
                </FieldDescription>
              )}
            </Field>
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
            <Button
              type="submit"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={!chosen || !!repoError || create.isPending}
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
