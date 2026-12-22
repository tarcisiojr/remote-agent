import { useEffect, useId, useRef, useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ArrowLeftIcon } from "lucide-react"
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
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { api, type BlueprintDetail, type BlueprintVersion } from "@/lib/api"
import { dockerfileTemplate, toggleBuild } from "@/lib/blueprint-files"
import { LoadError } from "./load-error"
import { SettingsGroupBlock } from "./settings-section"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

const BUILD_REFRESH_MS = 2000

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
    refetchInterval: (q) => (q.state.data?.versions[0]?.status === "building" ? BUILD_REFRESH_MS : false),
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
  const building = detail.versions[0]?.status === "building"
  const outdated = detail.latestVersion !== saved.version

  const load = (next: { devcontainer: string; dockerfile: string }, version: number) => {
    setSaved({ ...next, version })
    setDevcontainer(next.devcontainer)
    setDockerfile(next.dockerfile)
  }
  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.blueprints })

  const save = useMutation({
    mutationFn: () => api.updateBlueprint(detail.id, { devcontainer, dockerfile, baseVersion: saved.version }),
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
        <BackButton dirty={dirty} onClose={onClose} />
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 flex-col gap-1">
            <h2 ref={heading} tabIndex={-1} className="text-base font-semibold break-words outline-none">
              {detail.name}
            </h2>
            <p className="text-sm text-muted-foreground">
              {detail.version ? `Versão ${detail.version} em vigor.` : "Original em vigor."} Mudanças valem para
              sandboxes novas; as abertas continuam como estão.
            </p>
          </div>
          <Button
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={busy || dirty}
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
      <LatestBuild version={detail.versions[0]} />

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
          . <code>postStartCommand</code> roda a cada início da sandbox; <code>instructions</code> chega a todo agente.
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
            Comece por <code className="break-all">FROM {detail.baseImage}</code> e termine com <code>USER dev</code>. A
            rede do build é a mesma das sandboxes.
          </FieldDescription>
        </Field>
      )}

      {detail.editable && (
        <div className="flex flex-wrap items-center gap-2">
          <Button
            size="sm"
            className="pointer-coarse:h-11"
            disabled={busy || building || outdated || (!dirty && dockerfile === "")}
            onClick={() => save.mutate()}
          >
            {save.isPending && <Spinner data-icon="inline-start" />}
            {!dirty && dockerfile !== "" ? "Construir de novo" : "Salvar versão"}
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

      {detail.versions.length > 0 && (
        <SettingsGroupBlock
          title="Versões"
          action={
            detail.editable && (
              <ConfirmButton
                label="Restaurar original"
                title="Restaurar o blueprint original?"
                description="Todas as versões editadas são apagadas. As sandboxes abertas continuam como estão."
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
              </li>
            ))}
          </ul>
        </SettingsGroupBlock>
      )}
    </>
  )
}

function versionStatus(v: BlueprintVersion, current: number | undefined): string {
  if (v.status === "building") {
    return "construindo"
  }
  if (v.status === "failed") {
    return "falhou"
  }
  return v.version === current ? "em vigor" : ""
}

/** Andamento ou falha da última imagem; nada quando ela está pronta. */
function LatestBuild({ version }: { version?: BlueprintVersion }) {
  if (!version || version.status === "ready") {
    return null
  }
  const failed = version.status === "failed"
  return (
    <div className="flex flex-col gap-2">
      <p role={failed ? "alert" : "status"} className="flex items-center gap-2 text-sm">
        {!failed && <Spinner />}
        <span className={failed ? "text-destructive" : undefined}>
          {failed
            ? `A imagem da versão ${version.version} não foi construída. A anterior continua valendo.`
            : `Construindo a imagem da versão ${version.version}…`}
        </span>
      </p>
      {version.log && (
        <pre
          tabIndex={0}
          aria-label="Saída da construção"
          // Novas linhas entram embaixo: com a ordem invertida, a vista fica no fim.
          className="flex max-h-64 flex-col-reverse overflow-auto rounded-md bg-terminal px-3 py-2 font-mono text-xs text-terminal-foreground"
        >
          <code className="break-words whitespace-pre-wrap">{version.log}</code>
        </pre>
      )}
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
