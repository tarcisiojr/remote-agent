import { useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CheckCircle2Icon, UnplugIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api } from "@/lib/api"
import type { ScmStatus } from "@/lib/api/types"
import { SCM, type ScmProvider } from "@/lib/scm"
import { LoadError } from "./load-error"
import { SettingsSection } from "./settings-section"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

interface Connection {
  description: string
  tokenPlaceholder: string
  tokenHelp: ReactNode
  get: () => Promise<ScmStatus>
  connect: (baseUrl: string, token: string) => Promise<ScmStatus>
  disconnect: () => Promise<void>
}

const CONNECTIONS: Record<ScmProvider, Connection> = {
  gitlab: {
    description:
      "Usado para clonar repositórios nas suas sandboxes, abrir merge requests e responder comentários. O token fica no cofre e não é mostrado de novo.",
    tokenPlaceholder: "glpat-…",
    tokenHelp: (
      <>
        Crie em GitLab → Preferências → Tokens de acesso, com o escopo <code className="font-mono">api</code>.
      </>
    ),
    get: () => api.getGitLab(),
    connect: (baseUrl, token) => api.connectGitLab(baseUrl, token),
    disconnect: () => api.disconnectGitLab(),
  },
  github: {
    description:
      "Usado para clonar repositórios nas suas sandboxes, enviar branches, abrir pull requests e responder comentários. O token fica no cofre e não é mostrado de novo.",
    tokenPlaceholder: "github_pat_…",
    tokenHelp: (
      <>
        Crie em GitHub → Settings → Developer settings → Fine-grained tokens, com acesso aos repositórios que vai usar e
        as permissões <code className="font-mono">Contents</code>, <code className="font-mono">Pull requests</code> e{" "}
        <code className="font-mono">Issues</code> de leitura e escrita. Com Issues, o agente comenta, fecha e põe labels
        na issue que o acionou.
      </>
    ),
    get: () => api.getGitHub(),
    connect: (baseUrl, token) => api.connectGitHub(baseUrl, token),
    disconnect: () => api.disconnectGitHub(),
  },
}

/** Conexão da conta do usuário com o GitLab ou o GitHub. */
export function ScmSection({ provider }: { provider: ScmProvider }) {
  const { name } = SCM[provider]
  const connection = CONNECTIONS[provider]
  const queryClient = useQueryClient()
  const status = useQuery({
    queryKey: queryKeys.scmAccount(provider),
    queryFn: connection.get,
  })
  const [baseUrl, setBaseUrl] = useState("")
  const [token, setToken] = useState("")

  const connect = useMutation({
    mutationFn: () => connection.connect(baseUrl.trim() || status.data?.baseUrl || "", token.trim()),
    onSuccess: async (s) => {
      setToken("")
      await queryClient.invalidateQueries({ queryKey: queryKeys.scmAccount(provider) })
      toast.success(`Conectado como @${s.username}`)
    },
    onError: toastError("Não foi possível conectar"),
  })
  const disconnect = useMutation({
    mutationFn: connection.disconnect,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.scmAccount(provider) }),
    onError: toastError("Não foi possível desconectar"),
  })

  return (
    <SettingsSection id={provider} title={name} description={connection.description}>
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
                <FieldLabel htmlFor={`${provider}-url`}>Endereço do {name}</FieldLabel>
                <Input
                  id={`${provider}-url`}
                  className="font-mono"
                  placeholder={status.data.baseUrl}
                  value={baseUrl}
                  onChange={(e) => setBaseUrl(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor={`${provider}-token`}>Token de acesso pessoal</FieldLabel>
                <Input
                  id={`${provider}-token`}
                  type="password"
                  autoComplete="off"
                  className="font-mono"
                  placeholder={connection.tokenPlaceholder}
                  value={token}
                  onChange={(e) => setToken(e.target.value)}
                />
                <FieldDescription>{connection.tokenHelp}</FieldDescription>
              </Field>
              <Button
                type="submit"
                size="sm"
                className="self-start pointer-coarse:h-11"
                disabled={!token.trim() || connect.isPending}
              >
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
