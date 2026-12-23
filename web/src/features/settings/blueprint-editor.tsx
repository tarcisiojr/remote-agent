import { useEffect, useId, useRef, useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ArrowLeftIcon, OctagonXIcon } from "lucide-react"
import { toast } from "sonner"

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { api, type BlueprintDetail, type BlueprintVersion, type ImageCheck } from "@/lib/api"
import { dockerfileTemplate, toggleBuild } from "@/lib/blueprint-files"
import { BlueprintNetwork } from "./blueprint-network"
import { RunOutput, TrialStatus } from "./blueprint-runs"
import { BlueprintUpkeepBlock, TestRepoNote } from "./blueprint-upkeep"
import { CheckLine } from "./images/check-line"
import { ImageFindings } from "./images/image-findings"
import { LoadError } from "./load-error"
import { SettingsGroupBlock } from "./settings-section"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

const BUILD_REFRESH_MS = 2000
/** A verificação espera a vez, e nada depende dela. */
const SCAN_REFRESH_MS = 15_000

const running = (v?: BlueprintVersion) =>
  v?.status === "building" || v?.status === "scanning" || v?.status === "testing"

function refreshEvery({ versions, imageCheck }: BlueprintDetail): number | false {
  if (running(versions[0])) return BUILD_REFRESH_MS
  return [imageCheck, ...versions.map((v) => v.imageCheck)].some((c) => c?.status === "pending")
    ? SCAN_REFRESH_MS
    : false
}

/** Edição de um blueprint pelos arquivos que o definem, com versões. */
export function BlueprintEditor({
  id,
  onClose,
  onOpen,
}: {
  id: string
  onClose: () => void
  onOpen: (id: string) => void
}) {
  const detail = useQuery({
    queryKey: queryKeys.blueprint(id),
    queryFn: () => api.getBlueprint(id),
    refetchInterval: (q) => (q.state.data ? refreshEvery(q.state.data) : false),
  })
  return (
    <section className="flex max-w-4xl flex-col gap-6 px-6 py-5 lg:px-8">
      {detail.isPending && <Skeleton className="h-64 w-full" />}
      {detail.isError && !detail.data && (
        <>
          <BackButton dirty={false} onClose={onClose} />
          <LoadError what="o blueprint" error={detail.error} onRetry={() => void detail.refetch()} />
        </>
      )}
      {detail.data && <EditorForm key={id} detail={detail.data} onClose={onClose} onOpen={onOpen} />}
    </section>
  )
}

function EditorForm({
  detail,
  onClose,
  onOpen,
}: {
  detail: BlueprintDetail
  onClose: () => void
  onOpen: (id: string) => void
}) {
  const queryClient = useQueryClient()
  const ids = useId()
  // A lista sai da tela ao abrir ou duplicar um: o foco vem para o título.
  const heading = useRef<HTMLHeadingElement>(null)
  useEffect(() => heading.current?.focus(), [])
  // O que está no editor não muda sozinho quando a consulta atualiza o build.
  const [saved, setSaved] = useState({
    devcontainer: detail.devcontainer,
    dockerfile: detail.dockerfile,
    version: detail.latestVersion,
  })
  const [devcontainer, setDevcontainer] = useState(saved.devcontainer)
  const [dockerfile, setDockerfile] = useState(saved.dockerfile)
  const dirty = devcontainer !== saved.devcontainer || dockerfile !== saved.dockerfile
  const [networkDirty, setNetworkDirty] = useState(false)
  const latest = detail.versions[0]
  // Uma edição passa na frente da atualização da plataforma, e a cancela.
  const building = running(latest) && !latest.automatic
  /** A versão com as falhas abertas; 0 é o original. */
  const [inspecting, setInspecting] = useState<number>()
  // A automática tem os mesmos arquivos: não há o que carregar.
  const outdated =
    detail.latestVersion < saved.version || detail.versions.some((v) => v.version > saved.version && !v.automatic)
  /** O que está no editor é a versão que não passou: salvar de novo refaz o teste. */
  const retry =
    latest?.status === "rejected" && latest.devcontainer === devcontainer && latest.dockerfile === dockerfile

  const load = (next: { devcontainer: string; dockerfile: string }, version: number) => {
    setSaved({ ...next, version })
    setDevcontainer(next.devcontainer)
    setDockerfile(next.dockerfile)
  }
  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.blueprints })

  // A mesma consulta do bloco Manutenção: o teste de quem salva lê o repositório que outra pessoa escolheu.
  const upkeep = useQuery({ queryKey: queryKeys.upkeep(detail.id), queryFn: () => api.getUpkeep(detail.id) }).data
  const testRepo = upkeep?.repoUrl
  const save = useMutation({
    mutationFn: () =>
      api.updateBlueprint(detail.id, { devcontainer, dockerfile, baseVersion: saved.version, testRepo }),
    onSuccess: async ({ version, warnings }) => {
      load(version, version.version)
      if (warnings.length > 0) {
        toast.warning(`Versão ${version.version} salva, com avisos`, { description: warnings.join(". ") })
      } else if (version.status === "ready") {
        toast.success(`Versão ${version.version} salva`, { description: "Vale para as próximas sandboxes." })
      }
      await refresh()
    },
    onError: async (err) => {
      toast.error("Não foi possível salvar", { description: err.message })
      await refresh()
    },
  })
  const restore = useMutation({
    mutationFn: () => api.restoreBlueprint(detail.id),
    onSuccess: async () => {
      const fresh = await queryClient.fetchQuery({
        queryKey: queryKeys.blueprint(detail.id),
        queryFn: () => api.getBlueprint(detail.id),
      })
      load(fresh, fresh.latestVersion)
      toast.success("Blueprint original restaurado")
      await refresh()
    },
    onError: toastError("Não foi possível restaurar"),
  })
  const duplicate = useMutation({
    mutationFn: () => api.duplicateBlueprint(detail.id),
    onSuccess: async (copy) => {
      await refresh()
      onOpen(copy.id)
    },
    onError: toastError("Não foi possível duplicar"),
  })
  const busy = save.isPending || restore.isPending || duplicate.isPending

  const setBuild = (on: boolean) => {
    const next = toggleBuild(devcontainer, on)
    setDockerfile(on ? dockerfileTemplate(detail.baseImage) : "")
    if (next) {
      setDevcontainer(next)
    } else {
      toast.info(on ? "Falta ligar o Dockerfile" : "Falta desligar o Dockerfile", {
        description: `${on ? "Inclua" : "Tire"} "build": {"dockerfile": "Dockerfile"} ${on ? "no" : "do"} devcontainer.json.`,
      })
    }
  }

  return (
    <>
      <div className="flex flex-col gap-3">
        <BackButton dirty={dirty || networkDirty} onClose={onClose} />
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 flex-col gap-1">
            <h2 ref={heading} tabIndex={-1} className="text-base font-semibold break-words outline-none">
              {detail.name}
            </h2>
            <p className="text-sm text-muted-foreground">
              {detail.version ? `Versão ${detail.version} em vigor.` : "Original em vigor."} Mudanças nos arquivos valem
              para sandboxes novas; as abertas continuam como estão.
            </p>
          </div>
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={busy || dirty || networkDirty}
            onClick={() => duplicate.mutate()}
          >
            {duplicate.isPending && <Spinner data-icon="inline-start" />}
            Duplicar
          </Button>
        </div>
      </div>

      {!detail.editable && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          {detail.source === "builtin"
            ? "Este blueprint é do catálogo da empresa: só quem administra a plataforma pode editá-lo."
            : "Só quem criou este blueprint ou administra a plataforma pode editá-lo."}
        </p>
      )}
      <LatestBuild
        version={detail.versions[0]}
        current={detail.version}
        onInspect={inspecting === detail.versions[0]?.version ? undefined : setInspecting}
      />
      <TrialStatus detail={detail} />
      {detail.imageCheck?.blockedReason && (
        <BlockedAlert
          title="A imagem em vigor foi impedida: ela não abre sandboxes novas, e as abertas continuam."
          reason={detail.imageCheck.blockedReason}
          onInspect={inspecting === (detail.version ?? 0) ? undefined : () => setInspecting(detail.version ?? 0)}
        />
      )}
      {!detail.version && detail.imageCheck && (
        <CheckRow
          detail={detail}
          version={0}
          check={detail.imageCheck}
          open={inspecting === 0}
          onOpen={setInspecting}
        />
      )}

      <Field>
        <div className="flex min-h-8 items-center justify-between gap-3">
          <FieldLabel htmlFor={`${ids}-dev`} className="font-mono">
            devcontainer.json
          </FieldLabel>
          {detail.editable && detail.canBuild && dockerfile === "" && (
            <Button variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={() => setBuild(true)}>
              Adicionar Dockerfile
            </Button>
          )}
        </div>
        <CodeArea id={`${ids}-dev`} value={devcontainer} readOnly={!detail.editable} onChange={setDevcontainer} />
        <FieldDescription>
          Formato{" "}
          <a href="https://containers.dev" target="_blank" rel="noreferrer">
            Dev Container
          </a>
          . <code>postStartCommand</code> roda a cada início da sandbox; <code>instructions</code> chega a todo agente.{" "}
          <code>&quot;browser&quot;: true</code>, em <code>customizations.remote-agents</code>, dá a ele um navegador
          para ver e testar a aplicação.
        </FieldDescription>
      </Field>

      {dockerfile !== "" && (
        <Field>
          <div className="flex min-h-8 items-center justify-between gap-3">
            <FieldLabel htmlFor={`${ids}-docker`} className="font-mono">
              Dockerfile
            </FieldLabel>
            {detail.editable && (
              <Button variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={() => setBuild(false)}>
                Remover Dockerfile
              </Button>
            )}
          </div>
          <CodeArea id={`${ids}-docker`} value={dockerfile} readOnly={!detail.editable} onChange={setDockerfile} />
          <FieldDescription>
            Comece por <code className="break-all">FROM {detail.baseImage}</code> e termine com <code>USER dev</code>. O
            Dockerfile é construído com os destinos da organização, e não com a lista de rede deste blueprint.
          </FieldDescription>
        </Field>
      )}

      {detail.editable && (
        <div className="flex flex-wrap items-center gap-2">
          <Button
            size="sm"
            className="pointer-coarse:h-11"
            disabled={busy || building || outdated || (!dirty && dockerfile === "" && !retry)}
            onClick={() => save.mutate()}
          >
            {save.isPending && <Spinner data-icon="inline-start" />}
            {retry ? "Testar de novo" : !dirty && dockerfile !== "" ? "Construir de novo" : "Salvar versão"}
          </Button>
          {dirty && (
            <Button
              variant="ghost"
              size="sm"
              className="pointer-coarse:h-11"
              disabled={busy}
              onClick={() => load(saved, saved.version)}
            >
              Descartar alterações
            </Button>
          )}
          <TestRepoNote upkeep={upkeep} when="Ao salvar" />
          {outdated && (
            <p role="alert" className="flex flex-wrap items-center gap-2 text-sm">
              Há uma versão mais nova.
              <Button
                variant="outline"
                size="sm"
                className="pointer-coarse:h-11"
                onClick={() => load(detail, detail.latestVersion)}
              >
                Carregar versão {detail.latestVersion || "original"}
              </Button>
            </p>
          )}
        </div>
      )}

      <BlueprintNetwork id={detail.id} name={detail.name} onDirty={setNetworkDirty} />

      {detail.versions.length > 0 && (
        <SettingsGroupBlock
          title="Versões"
          action={
            detail.editable && (
              <ConfirmButton
                label="Restaurar original"
                title="Restaurar o blueprint original?"
                description={`Todas as versões editadas são apagadas. As sandboxes abertas continuam como estão.${upkeep?.saved ? " O workspace salvo continua o atual." : ""}`}
                disabled={busy || building}
                onConfirm={() => restore.mutate()}
              />
            )
          }
        >
          <ul className="flex flex-col divide-y divide-border border-y border-border">
            {detail.versions.map((v) => (
              <li key={v.version} className="flex min-h-11 flex-wrap items-center gap-x-3 gap-y-1 py-2 text-sm">
                <span>Versão {v.version}</span>
                <span className="text-xs text-muted-foreground">
                  {v.author},{" "}
                  {new Date(v.createdAt).toLocaleString("pt-BR", { dateStyle: "short", timeStyle: "short" })}
                </span>
                <span className="text-xs text-muted-foreground">{versionStatus(v, detail.version)}</span>
                {detail.editable && (
                  <Button
                    variant="ghost"
                    size="sm"
                    className="ml-auto pointer-coarse:h-11"
                    aria-label={`Trazer a versão ${v.version} para o editor`}
                    onClick={() => {
                      setDevcontainer(v.devcontainer)
                      setDockerfile(v.dockerfile)
                    }}
                  >
                    Trazer para o editor
                  </Button>
                )}
                {v.imageCheck && (
                  <CheckRow
                    detail={detail}
                    version={v.version}
                    check={v.imageCheck}
                    open={inspecting === v.version}
                    onOpen={setInspecting}
                  />
                )}
              </li>
            ))}
          </ul>
        </SettingsGroupBlock>
      )}
      <BlueprintUpkeepBlock detail={detail} />
    </>
  )
}

/** O resultado da verificação de uma versão, com as falhas abaixo ao abrir. */
function CheckRow({
  detail,
  version,
  check,
  open,
  onOpen,
}: {
  detail: BlueprintDetail
  version: number
  check: ImageCheck
  open: boolean
  onOpen: (version: number | undefined) => void
}) {
  const id = useId()
  return (
    <div className="flex w-full flex-col gap-1">
      <div className="flex flex-wrap items-center gap-x-3">
        <CheckLine check={check} />
        <Button
          variant="link"
          size="sm"
          className="px-0 pointer-coarse:h-11"
          aria-expanded={open}
          aria-controls={open ? id : undefined}
          aria-label={`${open ? "Fechar" : "Ver"} a verificação ${version ? `da versão ${version}` : "da imagem em vigor"}`}
          onClick={() => onOpen(open ? undefined : version)}
        >
          {open ? "Fechar" : "Ver falhas"}
        </Button>
      </div>
      {open && (
        <ImageFindings
          id={id}
          blueprintId={detail.id}
          version={version}
          check={check}
          canScan={detail.editable && version > 0 && !!check.digest}
        />
      )}
    </div>
  )
}

function versionStatus(v: BlueprintVersion, current: number | undefined): string {
  if (v.status === "building") {
    return "construindo"
  }
  if (v.status === "scanning") {
    return "verificando"
  }
  if (v.status === "failed") {
    return "falhou"
  }
  if (v.status === "blocked") {
    return "impedida"
  }
  if (v.status === "testing") {
    return "em teste"
  }
  if (v.status === "rejected") {
    return "não passou no teste"
  }
  return v.version === current ? "em vigor" : ""
}

/** Uma imagem que as regras não deixam usar, com o que fazer. */
function BlockedAlert({ title, reason, onInspect }: { title: string; reason?: string; onInspect?: () => void }) {
  return (
    <Alert variant="destructive" className="max-w-3xl">
      <OctagonXIcon aria-hidden />
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription className="flex flex-col items-start gap-2">
        {reason}
        {onInspect && (
          <Button variant="outline" size="sm" className="text-foreground pointer-coarse:h-11" onClick={onInspect}>
            Ver falhas
          </Button>
        )}
      </AlertDescription>
    </Alert>
  )
}

/** Andamento, falha ou impedimento da última imagem; nada quando ela está pronta. */
function LatestBuild({
  version,
  current,
  onInspect,
}: {
  version?: BlueprintVersion
  /** A que está em vigor; ausente, vale o original. */
  current?: number
  /** Abre as falhas; ausente, se já estão abertas. */
  onInspect?: (version: number) => void
}) {
  // O teste tem as próprias linhas, em TrialStatus.
  if (!version || ["ready", "testing", "rejected"].includes(version.status)) {
    return null
  }
  if (version.status === "blocked") {
    return (
      <BlockedAlert
        title={`A versão ${version.version} foi impedida. ${current ? `A versão ${current} continua valendo.` : "O original continua valendo."}`}
        reason={version.imageCheck?.blockedReason}
        onInspect={onInspect && (() => onInspect(version.version))}
      />
    )
  }
  const scanning = version.status === "scanning"
  const failed = version.status === "failed"
  return (
    <div className="flex flex-col gap-2">
      <p role={failed ? "alert" : "status"} className="flex items-center gap-2 text-sm">
        {!failed && <Spinner />}
        <span className={failed ? "text-destructive" : undefined}>
          {failed
            ? `A imagem da versão ${version.version} não foi construída. A anterior continua valendo.`
            : `${scanning ? "Verificando" : "Construindo"} a imagem da versão ${version.version}…`}
        </span>
      </p>
      {version.log && <RunOutput label="Saída da construção">{version.log}</RunOutput>}
    </div>
  )
}

function CodeArea({
  id,
  value,
  readOnly,
  onChange,
}: {
  id: string
  value: string
  readOnly: boolean
  onChange: (value: string) => void
}) {
  return (
    <Textarea
      id={id}
      value={value}
      readOnly={readOnly}
      spellCheck={false}
      autoCapitalize="off"
      autoCorrect="off"
      className="max-h-[60vh] min-h-40 font-mono leading-5"
      onChange={(e) => onChange(e.target.value)}
    />
  )
}

function BackButton({ dirty, onClose }: { dirty: boolean; onClose: () => void }) {
  const content = (
    <>
      <ArrowLeftIcon data-icon="inline-start" />
      Blueprints
    </>
  )
  if (dirty) {
    return (
      <ConfirmButton
        label={content}
        title="Descartar as alterações?"
        description="O que você mudou e não salvou será perdido."
        confirmLabel="Descartar"
        className="self-start"
        onConfirm={onClose}
      />
    )
  }
  return (
    <Button variant="ghost" size="sm" className="-ml-2 self-start pointer-coarse:h-11" onClick={onClose}>
      {content}
    </Button>
  )
}

function ConfirmButton({
  label,
  title,
  description,
  confirmLabel,
  className = "",
  disabled,
  onConfirm,
}: {
  label: ReactNode
  title: string
  description: string
  confirmLabel?: string
  className?: string
  disabled?: boolean
  onConfirm: () => void
}) {
  return (
    <AlertDialog>
      <AlertDialogTrigger
        render={
          <Button variant="ghost" size="sm" className={`-mx-2 pointer-coarse:h-11 ${className}`} disabled={disabled} />
        }
      >
        {label}
      </AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancelar</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={onConfirm}>
            {confirmLabel ?? label}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
