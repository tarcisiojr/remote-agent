import { useId, useState, type ReactNode, type RefObject } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CopyIcon, LaptopIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import type { SandboxView } from "@/features/sessions/model"
import { copyText } from "@/features/settings/copy-row"
import { LoadError } from "@/features/settings/load-error"
import { api, type EditorAccess, type EditorCode, type PolicyOrigin, type SandboxEditors } from "@/lib/api"
import { formatDuration, formatUntil } from "@/lib/duration"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { accessText, connectCommand, editorCommands, installCommand, likelyDownload, systemName } from "./setup"
import { useEditors } from "./use-editors"
import { useWebEditor } from "./use-web-editor"
import { WebEditorPanel } from "./web-editor-panel"

/** As formas de abrir a sandbox num editor: no navegador e na máquina da pessoa. */
export function EditorDialog({
  sandbox,
  open,
  onOpenChange,
  finalFocus,
}: {
  sandbox: SandboxView
  open: boolean
  onOpenChange: (open: boolean) => void
  /** Quem recebe o foco ao fechar, se não for quem abriu. */
  finalFocus?: RefObject<HTMLElement | null>
}) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent finalFocus={finalFocus} className="max-h-[85dvh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>Abrir no editor</DialogTitle>
          <DialogDescription>
            Veja e mude os arquivos de <span className="break-words">“{sandbox.label}”</span>, também com o agente
            trabalhando.
          </DialogDescription>
        </DialogHeader>
        {/* Montado a cada abertura: um código criado antes não volta. */}
        <EditorPanel sandbox={sandbox} />
      </DialogContent>
    </Dialog>
  )
}

function EditorPanel({ sandbox }: { sandbox: SandboxView }) {
  const machine = useEditors(sandbox, true)
  const browser = useWebEditor(sandbox, true)
  const asked = [machine.query, browser.query].filter((q) => q.fetchStatus !== "idle" || !q.isPending)
  const failed = asked.find((q) => q.isError && !q.data)
  if (failed) {
    return (
      <LoadError what="os editores da sandbox" error={failed.error} onRetry={() => asked.forEach((q) => q.refetch())} />
    )
  }
  if (asked.some((q) => !q.data)) return <Skeleton className="h-40 w-full" />
  const [data, web] = [machine.query.data, browser.query.data]
  // Encerrado pela regra, a pessoa ainda lê por quê.
  const showsWeb = !!web && ((browser.on && web.allowed.value) || !!web.editor)
  const closed = (web ?? data)?.allowed
  return (
    <>
      {showsWeb && (
        <Option
          title="No navegador"
          about="Um editor completo em outra aba: arquivos, busca, completar código, commit e envio do branch. Não tem terminal e não roda o projeto; isso continua na sessão. Foi feito para a tela de um computador."
        >
          <WebEditorPanel sandboxId={sandbox.id} data={web} on={browser.on} />
        </Option>
      )}
      {machine.usable && data && (
        <Option
          title="Na sua máquina"
          about="O editor que você já usa abre a sandbox por SSH. Os arquivos, os comandos e as extensões do projeto rodam nela, com a rede dela."
        >
          {data.accesses.length > 0 && <Accesses sandboxId={sandbox.id} accesses={data.accesses} />}
          {data.allowed.value ? (
            <Steps sandboxId={sandbox.id} data={data} />
          ) : (
            <NotAllowed origin={data.allowed.origin} />
          )}
        </Option>
      )}
      {!showsWeb &&
        !machine.usable &&
        (!browser.on ? (
          <p className="text-sm text-pretty">Retome a sandbox para abrir um editor.</p>
        ) : (
          closed && <NotAllowed origin={closed.origin} />
        ))}
    </>
  )
}

function NotAllowed({ origin }: { origin: PolicyOrigin }) {
  return (
    <p className="text-sm text-pretty">
      {origin === "team" ? "O time" : "A organização"} não deixa abrir as sandboxes no editor. A regra fica em
      Configurações, Segurança.
    </p>
  )
}

/** Uma das formas de abrir a sandbox. */
function Option({ title, about, children }: { title: string; about: string; children: ReactNode }) {
  const id = useId()
  return (
    <section
      aria-labelledby={id}
      className="flex min-w-0 flex-col gap-3 border-t border-border pt-4 first-of-type:border-t-0 first-of-type:pt-0"
    >
      <div className="flex flex-col gap-1">
        <h3 id={id} className="text-sm font-semibold">
          {title}
        </h3>
        <p className="text-sm text-pretty text-muted-foreground">{about}</p>
      </div>
      {children}
    </section>
  )
}

function Accesses({ sandboxId, accesses }: { sandboxId: string; accesses: EditorAccess[] }) {
  const id = useId()
  const queryClient = useQueryClient()
  const end = useMutation({
    mutationFn: (accessId: string) => api.endEditor(sandboxId, accessId),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.sandboxEditors(sandboxId) }),
    onError: toastError("Não foi possível encerrar o acesso"),
  })
  const now = new Date()
  return (
    <section aria-labelledby={id} className="flex flex-col gap-1.5">
      <h4 id={id} className="text-sm font-medium">
        Máquinas ligadas
      </h4>
      <ul aria-labelledby={id} className="flex flex-col divide-y divide-border border-y border-border">
        {accesses.map((access) => (
          <li key={access.id} className="flex items-center gap-3 py-2">
            <LaptopIcon
              aria-hidden
              className={`size-4 shrink-0 ${access.connections > 0 ? "text-primary" : "text-muted-foreground"}`}
            />
            <div className="flex min-w-0 flex-1 flex-col">
              <span className="text-sm">{systemName(access.device)}</span>
              <span className="text-xs text-pretty text-muted-foreground">{accessText(access, now)}</span>
            </div>
            <Button
              variant="outline"
              size="sm"
              className="shrink-0 pointer-coarse:h-11"
              aria-label={`Encerrar o acesso de ${systemName(access.device)}`}
              disabled={end.isPending}
              onClick={() => end.mutate(access.id)}
            >
              Encerrar
            </Button>
          </li>
        ))}
      </ul>
    </section>
  )
}

function Steps({ sandboxId, data }: { sandboxId: string; data: SandboxEditors }) {
  const { origin } = window.location
  return (
    <ol className="flex flex-col gap-5">
      <Step n={1} title="Instale o ra-editor, uma vez por máquina">
        <Install origin={origin} />
      </Step>
      <Step n={2} title="Ligue a sua máquina a esta sandbox">
        <Connect sandboxId={sandboxId} data={data} origin={origin} />
      </Step>
      <Step n={3} title="Abra o projeto">
        <div className="flex flex-col gap-2">
          {editorCommands(sandboxId).map(({ name, command }) => (
            <Command key={name} label={name} text={command} named />
          ))}
        </div>
        <p className="text-xs text-pretty text-muted-foreground">
          Na primeira vez, o editor baixa a parte dele que roda na sandbox. Se a conexão não terminar, veja os destinos
          recusados no menu da sandbox. Ligar um editor numa máquina que não é sua deixa os arquivos ao alcance de quem
          a usa.
        </p>
      </Step>
    </ol>
  )
}

function Step({ n, title, children }: { n: number; title: string; children: ReactNode }) {
  return (
    <li className="flex min-w-0 flex-col gap-2">
      <h4 className="text-sm font-medium">
        {n}. {title}
      </h4>
      {children}
    </li>
  )
}

function Install({ origin }: { origin: string }) {
  const id = useId()
  const list = useQuery({ queryKey: queryKeys.editorDownloads, queryFn: () => api.listEditorDownloads() })
  const [chosen, setChosen] = useState("")
  if (list.isError) {
    return <LoadError what="o ra-editor" error={list.error} onRetry={() => void list.refetch()} />
  }
  if (!list.data) return <Skeleton className="h-20 w-full" />
  const download = list.data.find((d) => d.name === (chosen || likelyDownload(list.data, navigator.userAgent)))
  if (!download) {
    return (
      <p className="text-sm text-pretty">
        Esta instalação não oferece o programa. Peça a quem a administra a imagem web da mesma versão.
      </p>
    )
  }
  return (
    <>
      <OptionSelect
        id={id}
        label="Sistema da sua máquina"
        options={list.data.map((d) => ({ value: d.name, label: systemName(d.name) }))}
        value={download.name}
        onChange={setChosen}
      />
      <Command label="Instalação" text={installCommand(download, origin)} />
      <p className="text-xs text-pretty text-muted-foreground">
        O comando confere a soma SHA-256 do arquivo antes de deixá-lo rodar.
      </p>
    </>
  )
}

function Connect({ sandboxId, data, origin }: { sandboxId: string; data: SandboxEditors; origin: string }) {
  const queryClient = useQueryClient()
  const [created, setCreated] = useState<(EditorCode & { before: string[] }) | null>(null)
  const create = useMutation({
    mutationFn: () => api.createEditorCode(sandboxId),
    onSuccess: (code) => {
      setCreated({ ...code, before: data.accesses.map((a) => a.id) })
      return queryClient.invalidateQueries({ queryKey: queryKeys.sandboxEditors(sandboxId) })
    },
    onError: toastError("Não foi possível criar o código"),
  })
  const now = new Date()
  const used = !!created && data.accesses.some((a) => !created.before.includes(a.id))
  const waiting = !!created && !used && new Date(created.expiresAt) > now
  const full = data.accesses.length >= data.limit
  return (
    <>
      <Command label="Conexão" text={connectCommand(origin)} />
      {waiting && (
        <div className="flex min-w-0 items-center gap-2">
          <code className="min-w-0 flex-1 rounded-md bg-muted px-2 py-1.5 font-mono text-sm break-all">
            {created.code}
          </code>
          <Button
            variant="outline"
            size="sm"
            className="shrink-0 pointer-coarse:h-11"
            onClick={() => void copyText(created.code, "Código do editor")}
          >
            <CopyIcon data-icon="inline-start" />
            Copiar código
          </Button>
        </div>
      )}
      <p role="status" className="text-xs text-pretty text-muted-foreground">
        {used
          ? "Máquina ligada. Abra o projeto com um dos comandos abaixo."
          : waiting
            ? `Cole o código quando o programa pedir. Ele serve uma vez e vence ${formatUntil(new Date(created.expiresAt), now)}.`
            : created
              ? "O código venceu. Crie outro para continuar."
              : `O programa pede um código. O acesso vale por ${formatDuration(data.seconds.value)}, só nesta sandbox, e acaba se você sair da plataforma ou se ela for suspensa.`}
      </p>
      {full && !waiting && (
        <p className="text-sm text-pretty">
          Esta sandbox já tem {data.limit} máquinas ligadas. Encerre uma para ligar outra.
        </p>
      )}
      {!waiting && (
        <Button
          variant={used ? "outline" : "default"}
          size="sm"
          className="self-start pointer-coarse:h-11"
          disabled={full || create.isPending}
          onClick={() => create.mutate()}
        >
          {create.isPending && <Spinner data-icon="inline-start" />}
          {used ? "Ligar outra máquina" : "Criar código"}
        </Button>
      )}
    </>
  )
}

/** Um comando inteiro à vista, com o botão que o copia. */
function Command({ label, text, named }: { label: string; text: string; named?: boolean }) {
  return (
    <div className="flex min-w-0 items-start gap-1 rounded-md bg-muted py-1 pr-1 pl-2">
      {named && <span className="w-16 shrink-0 py-1 text-xs text-muted-foreground">{label}</span>}
      <pre className="min-w-0 flex-1 py-1 font-mono text-xs break-all whitespace-pre-wrap">
        <code>{text}</code>
      </pre>
      <Button
        variant="ghost"
        size="icon-sm"
        className="shrink-0 pointer-coarse:size-11"
        aria-label={`Copiar o comando: ${label}`}
        onClick={() => void copyText(text, label)}
      >
        <CopyIcon />
      </Button>
    </div>
  )
}
