import { useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CheckCircle2Icon, UnplugIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api } from "@/lib/api"
import { LoadError } from "./load-error"
import { SettingsSection } from "./settings-section"

/** Conexão da conta do usuário com o GitLab (clone, MRs e automação). */
export function GitLabSection() {
  const queryClient = useQueryClient()
  const status = useQuery({
    queryKey: ["gitlab"],
    queryFn: () => api.getGitLab(),
  })
  const [baseUrl, setBaseUrl] = useState("")
  const [token, setToken] = useState("")

  const connect = useMutation({
    mutationFn: () => api.connectGitLab(baseUrl.trim() || status.data?.baseUrl || "", token.trim()),
    onSuccess: async (s) => {
      setToken("")
      await queryClient.invalidateQueries({ queryKey: ["gitlab"] })
      toast.success(`Conectado como @${s.username}`)
    },
    onError: (err) => toast.error("Não foi possível conectar", { description: err.message }),
  })
  const disconnect = useMutation({
    mutationFn: () => api.disconnectGitLab(),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["gitlab"] }),
    onError: (err) => toast.error("Não foi possível desconectar", { description: err.message }),
  })

  return (
    <SettingsSection
      title="GitLab"
      description="Usado para clonar repositórios nas suas sandboxes, abrir merge requests e responder comentários. O token fica no cofre e não é mostrado de novo."
    >
      {status.isPending && <Skeleton className="h-8 w-64" />}
      {status.isError && <LoadError what="a conexão" error={status.error} onRetry={() => void status.refetch()} />}
      {status.data?.configured ? (
        <div className="flex flex-wrap items-center gap-3 text-sm">
          <CheckCircle2Icon aria-hidden className="size-4 text-success" />
          <span>
            Conectado como <strong className="font-medium">@{status.data.username}</strong> em{" "}
            <span className="font-mono text-muted-foreground">{status.data.baseUrl}</span>
          </span>
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => disconnect.mutate()}
            disabled={disconnect.isPending}
          >
            <UnplugIcon data-icon="inline-start" />
            Desconectar
          </Button>
        </div>
      ) : (
        status.data && (
          <form
            className="max-w-md"
            onSubmit={(e) => {
              e.preventDefault()
              if (token.trim()) connect.mutate()
            }}
          >
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="gitlab-url">Endereço do GitLab</FieldLabel>
                <Input
                  id="gitlab-url"
                  className="font-mono"
                  placeholder={status.data.baseUrl}
                  value={baseUrl}
                  onChange={(e) => setBaseUrl(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="gitlab-token">Token de acesso pessoal</FieldLabel>
                <Input
                  id="gitlab-token"
                  type="password"
                  autoComplete="off"
                  className="font-mono"
                  placeholder="glpat-…"
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                />
                <FieldDescription>
                  Crie em GitLab → Preferências → Tokens de acesso, com o escopo <code className="font-mono">api</code>.
                </FieldDescription>
              </Field>
              <Button type="submit" size="sm" className="self-start pointer-coarse:h-11" disabled={!token.trim() || connect.isPending}>
                {connect.isPending && <Spinner data-icon="inline-start" />}
                Conectar
              </Button>
            </FieldGroup>
          </form>
        )
      )}
    </SettingsSection>
  )
}
