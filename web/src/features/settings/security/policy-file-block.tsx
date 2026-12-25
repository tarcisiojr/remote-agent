import { useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { DownloadIcon, FileUpIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { api, ApiError, type PolicyComparison, type PolicyProfile, type PolicySource } from "@/lib/api"
import { dockerInUse, webEditorsNote } from "@/lib/policy-rules"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import type { SettingsSectionId } from "../sections"
import { SettingsGroupBlock } from "../settings-section"
import { useRefreshTeams } from "../teams/use-refresh-teams"
import { PolicyComparisonView } from "./policy-comparison"

const PROFILES: { id: PolicyProfile; name: string; about: string }[] = [
  { id: "standard", name: "Padrão", about: "As regras de uma instalação nova." },
  {
    id: "restricted",
    name: "Restrito",
    about:
      "Fecha Docker, preview, navegador, editores, variáveis de time, revisor, convites, webhooks dos times, contas dos times e tokens de API, impede imagens não verificadas, encurta o login no navegador e exige segundo fator de quem entra com senha.",
  },
]

/** O maior arquivo que o control plane aceita. */
const MAX_FILE = 64 * 1024

interface Compared {
  /** Muda a cada comparação, para a tela recomeçar e o foco ir a ela. */
  id: number
  name: string
  source: PolicySource
  result: PolicyComparison
}

/** Troca as regras da organização de uma vez, por um perfil pronto ou arquivo, depois de mostrar o que muda. */
export function PolicyFileBlock({ onOpen }: { onOpen: (section: SettingsSectionId) => void }) {
  const input = useRef<HTMLInputElement>(null)
  /** O botão que abriu a comparação: o foco volta a ele quando ela fecha. */
  const opener = useRef<HTMLElement>(null)
  const [compared, setCompared] = useState<Compared>()
  const queryClient = useQueryClient()
  const refreshTeams = useRefreshTeams()
  const refresh = () =>
    Promise.all([
      refreshTeams(),
      queryClient.invalidateQueries({ queryKey: queryKeys.apiTokenPolicy }),
      queryClient.invalidateQueries({ queryKey: queryKeys.profilePolicy }),
    ])
  const compare = useMutation({
    mutationFn: async ({ name, source }: { name: string; source: PolicySource | File }) => {
      if (source instanceof File && source.size > MAX_FILE) {
        throw new Error("O arquivo passa de 64 KB.")
      }
      const from = source instanceof File ? { file: await readText(source) } : source
      return { name, source: from, result: await api.comparePolicy(from) }
    },
    onSuccess: (next) => setCompared((last) => ({ ...next, id: (last?.id ?? 0) + 1 })),
    onError: toastError("Não foi possível comparar"),
  })
  const close = () => {
    setCompared(undefined)
    opener.current?.focus()
  }
  const apply = useMutation({
    mutationFn: ({ source, result }: Compared) => api.applyPolicy(source, result.revision),
    onSuccess: ({ changes }) => {
      toast.success(changes.length === 1 ? "1 regra mudou" : `${changes.length} regras mudaram`)
      close()
    },
    onError: (err) => {
      // As outras falhas aparecem na comparação, com o que fazer.
      if (!endedBy(err)) toastError("Nenhuma regra mudou")(err)
    },
    onSettled: refresh,
  })
  const download = useMutation({
    mutationFn: () => api.exportPolicy(),
    onSuccess: (doc) => {
      const link = document.createElement("a")
      link.href = URL.createObjectURL(new Blob([JSON.stringify(doc, null, 2) + "\n"], { type: "application/json" }))
      link.download = "politica-de-seguranca.json"
      link.click()
      URL.revokeObjectURL(link.href)
    },
    onError: toastError("O arquivo não foi baixado"),
  })
  const closes = (rule: string) => !!compared?.result.changes.some((c) => c.rule === rule && c.to === false)
  const closesDocker = closes("sandbox.docker")
  const docker = useQuery({
    queryKey: queryKeys.dockerSandboxes(""),
    queryFn: () => api.countDockerSandboxes(),
    enabled: closesDocker,
  })
  const closesWebEditor = closes("sandbox.webEditor")
  const webEditors = useQuery({
    queryKey: queryKeys.webEditors(""),
    queryFn: () => api.countWebEditors(),
    enabled: closesWebEditor,
  })
  const start = (name: string, source: PolicySource | File) => {
    apply.reset()
    compare.mutate({ name, source })
  }
  const busy = compare.isPending || apply.isPending
  const waiting = (name: string) => compare.isPending && compare.variables.name === name

  return (
    <SettingsGroupBlock title="Perfis e arquivo">
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Mude as regras da organização de uma vez. Nada muda antes de você ver a comparação e aplicar.
      </p>
      <ul className="flex flex-col divide-y divide-border border-y border-border">
        {PROFILES.map(({ id, name, about }) => (
          <li key={id} className="flex flex-col gap-2 py-3 md:flex-row md:items-center md:justify-between md:gap-8">
            <div className="flex max-w-[60ch] min-w-0 flex-col gap-1">
              <p className="text-sm font-medium">{name}</p>
              <p className="text-sm text-muted-foreground">{about}</p>
            </div>
            <Button
              variant="outline"
              size="sm"
              className="self-start md:self-auto pointer-coarse:h-11"
              aria-label={`Comparar com o ${name}`}
              disabled={busy}
              onClick={(e) => {
                opener.current = e.currentTarget
                start(name, { profile: id })
              }}
            >
              {waiting(name) && <Spinner data-icon="inline-start" />}
              Comparar
            </Button>
          </li>
        ))}
        <li className="flex flex-col gap-2 py-3 md:flex-row md:items-center md:justify-between md:gap-8">
          <div className="flex max-w-[60ch] min-w-0 flex-col gap-1">
            <p className="text-sm font-medium">Arquivo</p>
            <p className="text-sm text-muted-foreground">
              Guarde as regras de hoje ou traga as de outra instalação. Não leva segredos, pessoas nem times, mas leva
              os nomes dos branches protegidos e a label dos MRs.
            </p>
          </div>
          <div className="flex shrink-0 flex-wrap gap-2">
            <input
              ref={input}
              type="file"
              accept=".json,application/json"
              className="hidden"
              aria-label="Arquivo de política"
              onChange={(e) => {
                const file = e.target.files?.[0]
                // Escolher o mesmo arquivo de novo também conta.
                e.target.value = ""
                if (file) start(file.name, file)
              }}
            />
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={download.isPending}
              onClick={() => download.mutate()}
            >
              {download.isPending ? <Spinner data-icon="inline-start" /> : <DownloadIcon data-icon="inline-start" />}
              Exportar
            </Button>
            <Button
              variant="outline"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={busy}
              onClick={(e) => {
                opener.current = e.currentTarget
                input.current?.click()
              }}
            >
              <FileUpIcon data-icon="inline-start" />
              Comparar um arquivo
            </Button>
          </div>
        </li>
      </ul>
      {compared && (
        <PolicyComparisonView
          key={compared.id}
          name={compared.name}
          result={compared.result}
          inUse={{
            "sandbox.docker": docker.isError
              ? "Não foi possível contar as sandboxes com Docker."
              : dockerInUse(docker.data, false),
            "sandbox.webEditor": webEditorsNote(webEditors),
          }}
          ended={compared.result.needsOwnFactor ? "factor" : endedBy(apply.error)}
          busy={busy}
          applying={apply.isPending}
          onApply={() => apply.mutate(compared)}
          onAgain={() => start(compared.name, compared.source)}
          onClose={close}
          onOpenFactor={() => onOpen("password")}
        />
      )}
    </SettingsGroupBlock>
  )
}

/**
 * Se a falha ao aplicar encerra a comparação: outra pessoa mudou as regras, ou a resposta se perdeu e não se sabe
 * se elas mudaram; ou falta o segundo fator de quem aplica. Só uma recusa do control plane garante que não.
 */
function endedBy(err: unknown): "stale" | "unconfirmed" | "factor" | undefined {
  if (!err) return undefined
  const status = err instanceof ApiError ? err.status : 0
  if (err instanceof ApiError && err.code === "second_factor_needed") return "factor"
  if (err instanceof ApiError && err.code === "conflict") return "stale"
  return status >= 400 && status < 500 ? undefined : "unconfirmed"
}

/** O texto como foi escrito. Trocar o que não é UTF-8 por outro caractere mudaria um nome sem a pessoa saber. */
async function readText(file: File): Promise<string> {
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(await file.arrayBuffer())
  } catch {
    throw new Error("O arquivo não está em UTF-8. Salve-o com essa codificação e compare de novo.")
  }
}
