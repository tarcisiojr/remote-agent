import { useId, useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { TriangleAlertIcon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useMe } from "@/features/auth/auth-gate"
import { api, type CleanupSettings, type DiskRecovery, type ImageCleanup, type ImageLeftover } from "@/lib/api"
import { day, sizeText } from "@/lib/image-check"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton, ConfirmDialog } from "../confirm-delete-button"
import { LoadError } from "../load-error"
import { RuleList, RuleRow } from "../security/rule-row"
import { SettingsGroupBlock } from "../settings-section"

/** Quantas imagens aparecem antes de "Mostrar todas". */
const SHORT_LIST = 5
const ON_REQUEST = "on-request"

const moment = (at: string) => new Date(at).toLocaleString("pt-BR", { dateStyle: "short", timeStyle: "short" })
/** O nome sem o endereço do registry, que é o mesmo em todas. */
const shortRef = (ref: string) => ref.replace(/^[^/]*[.:][^/]*\//, "")
const imagesText = (n: number) => (n === 1 ? "1 imagem" : `${n} imagens`)

/** As imagens que ninguém usa: o que a plataforma faz com elas, quais são e quanto ocupam. */
export function ImageCleanupBlock() {
  const queryClient = useQueryClient()
  const cleanup = useQuery({
    queryKey: queryKeys.imageCleanup,
    queryFn: () => api.getImageCleanup(),
    // A lista e a parada do registry acontecem sozinhas, pouco depois do pedido.
    refetchInterval: ({ state: { data } }) => (data && (listing(data) || recovering(data.disk)) ? 5000 : false),
  })
  const save = useMutation({
    mutationFn: (settings: CleanupSettings) => api.setImageCleanup(settings),
    onSuccess: (data) => queryClient.setQueryData(queryKeys.imageCleanup, data),
    onError: toastError("Não foi possível mudar a limpeza"),
  })
  const { data } = cleanup
  return (
    <SettingsGroupBlock title="Imagens sem uso">
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Imagens de versões antigas que nenhum blueprint, agente ou sandbox usa, nem as suspensas.
      </p>
      {cleanup.isPending && <Skeleton className="h-32 w-full" />}
      {cleanup.isError && !data && (
        <LoadError what="as imagens sem uso" error={cleanup.error} onRetry={() => void cleanup.refetch()} />
      )}
      {data && !data.supported && (
        <p className="max-w-[65ch] text-sm">As imagens ficam em um registry externo. A limpeza é feita nele.</p>
      )}
      {data?.supported && (
        <>
          <RuleList>
            <ModeRow data={data} saving={save.isPending} onSave={save.mutate} />
            {data.disk && <DiskRow data={data} disk={data.disk} saving={save.isPending} onSave={save.mutate} />}
          </RuleList>
          {data.mode !== "off" && <Leftovers data={data} />}
        </>
      )}
    </SettingsGroupBlock>
  )
}

const listing = (c: ImageCleanup) => c.mode !== "off" && !c.lastRunAt && !c.lastError
const recovering = (disk?: DiskRecovery) => !!disk && !!(disk.requestedAt || disk.stoppedAt)

/** Tudo o que se escolhe vai junto; a hora só vai onde a plataforma pode parar o registry. */
const settingsOf = ({ mode, disk }: ImageCleanup): CleanupSettings =>
  disk?.available && disk.hour !== undefined ? { mode, compactHour: disk.hour, timeZone: disk.timeZone } : { mode }

interface RowProps {
  data: ImageCleanup
  saving: boolean
  onSave: (settings: CleanupSettings) => void
}

function ModeRow({ data, saving, onSave }: RowProps) {
  const id = useId()
  const [confirming, setConfirming] = useState(false)
  const change = (mode: ImageCleanup["mode"]) => onSave({ ...settingsOf(data), mode })
  const n = data.leftovers.length
  return (
    <RuleRow
      label="O que fazer com elas"
      htmlFor={id}
      help="A lista é refeita uma vez por dia. Uma imagem que volta a ser usada sai dela, e a contagem recomeça."
      note={data.lastRunAt && `Última lista: ${moment(data.lastRunAt)}`}
    >
      <OptionSelect
        id={id}
        disabled={saving}
        options={[
          { value: "off", label: "Desligado" },
          { value: "report", label: "Só relatar" },
          {
            value: "delete",
            label: `Apagar depois de ${data.waitDays} dias sem uso`,
            unavailable: data.lastRunAt ? undefined : "relate primeiro",
          },
        ]}
        value={data.mode}
        onChange={(mode) => {
          if (mode === data.mode) return
          if (mode === "delete") setConfirming(true)
          else change(mode as ImageCleanup["mode"])
        }}
      />
      <ConfirmDialog
        open={confirming}
        onOpenChange={setConfirming}
        title="Apagar imagens sem uso?"
        description={`${
          n === 0
            ? `As imagens que entrarem na lista serão apagadas quando completarem ${data.waitDays} dias nela.`
            : n === 1
              ? `A imagem da lista será apagada quando completar ${data.waitDays} dias nela.`
              : `As ${n} imagens da lista serão apagadas quando completarem ${data.waitDays} dias nela.`
        } Para voltar a uma versão antiga, será preciso construí-la de novo.`}
        confirmLabel="Ligar a limpeza"
        onConfirm={() => change("delete")}
      />
    </RuleRow>
  )
}

function DiskRow({ data, disk, saving, onSave }: RowProps & { disk: DiskRecovery }) {
  const id = useId()
  const queryClient = useQueryClient()
  const manages = allows(useMe(), "images:clean")
  const request = useMutation({
    mutationFn: () => api.compactRegistry(),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.imageCleanup }),
    onError: toastError("Não foi possível recuperar o disco"),
  })
  const busy = recovering(disk)
  const zone = disk.timeZone || Intl.DateTimeFormat().resolvedOptions().timeZone
  const known = disk.pendingBytes > 0 ? `Cerca de ${sizeText(disk.pendingBytes)} a recuperar. ` : ""
  return (
    <RuleRow
      label="Recuperar o disco"
      htmlFor={disk.available ? id : undefined}
      help={
        <>
          O espaço só volta depois de recuperar o disco. Isso para o registry por alguns minutos: sandboxes ligadas
          continuam, e as novas podem demorar a abrir.
          {disk.error && !busy && <Problem>A última tentativa falhou: {disk.error}.</Problem>}
          {disk.doubt && !busy && (
            <span className="mt-1 block">A última recuperação não foi conferida: {disk.doubt}.</span>
          )}
          {disk.paused && disk.hour !== undefined && !busy && (
            <Problem>
              O disco não voltou em duas tentativas. A plataforma não tenta mais sozinha: peça por aqui.
            </Problem>
          )}
        </>
      }
    >
      {disk.available ? (
        <>
          <OptionSelect
            id={id}
            disabled={saving}
            options={[
              { value: ON_REQUEST, label: "Só quando eu pedir" },
              ...Array.from({ length: 24 }, (_, h) => ({ value: String(h), label: `Todo dia, às ${h}h` })),
            ]}
            value={disk.hour === undefined ? ON_REQUEST : String(disk.hour)}
            onChange={(v) =>
              onSave(
                v === ON_REQUEST ? { mode: data.mode } : { mode: data.mode, compactHour: Number(v), timeZone: zone }
              )
            }
          />
          {disk.hour !== undefined && (
            <p className="text-xs text-muted-foreground">
              {data.mode === "off"
                ? "Com a limpeza desligada, ele só para quando você pedir."
                : `Horário de ${zone}. Só para se houver o que recuperar.`}
            </p>
          )}
          <p role="status" className="text-xs text-muted-foreground">
            {busy
              ? "Recuperando o disco. Builds novos esperam na fila."
              : `${known}${disk.lastAt ? `Última vez: ${moment(disk.lastAt)}` : "Ainda não foi feito"}`}
          </p>
          {manages && !busy && (
            <ConfirmDeleteButton
              label="Recuperar o disco agora"
              text="Recuperar agora"
              icon={null}
              className="self-start border border-border"
              title="Parar o registry e recuperar o disco?"
              description="Ele para por alguns minutos, assim que nenhuma imagem estiver sendo construída ou verificada. Sandboxes ligadas continuam; as novas podem demorar a abrir."
              confirmLabel="Recuperar o disco"
              disabled={request.isPending}
              onConfirm={() => request.mutate()}
            />
          )}
        </>
      ) : (
        <p className="text-sm">
          Para recuperar o disco por aqui, ligue <code className="font-mono text-xs">registry.compact.enabled</code> no
          chart.
        </p>
      )}
    </RuleRow>
  )
}

const Problem = ({ children }: { children: ReactNode }) => (
  <span className="mt-1 flex items-start gap-1.5 break-words text-foreground">
    <TriangleAlertIcon aria-hidden className="mt-0.5 size-3.5 shrink-0" />
    <span className="min-w-0">{children}</span>
  </span>
)

/** A última lista, com o total e a ação de apagar uma antes da hora. */
function Leftovers({ data }: { data: ImageCleanup }) {
  const queryClient = useQueryClient()
  const manages = allows(useMe(), "images:clean")
  const [all, setAll] = useState(false)
  const remove = useMutation({
    mutationFn: (ref: string) => api.deleteImageLeftover(ref),
    // Também na falha: se algo voltou a usá-la, ela saiu da lista.
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.imageCleanup }),
    onError: toastError("A imagem não foi apagada"),
  })
  const n = data.leftovers.length
  const when = (l: ImageLeftover) => `Sem uso desde ${day(l.since)}${l.deletesAt ? `. Sai em ${day(l.deletesAt)}` : ""}`
  return (
    <div className="flex flex-col gap-2">
      {data.lastError && (
        <p className="max-w-[65ch] text-sm">
          <Problem>A última limpeza falhou, e será tentada de novo em uma hora: {data.lastError}.</Problem>
        </p>
      )}
      <p role="status" className="text-sm font-medium">
        {listing(data) && "Fazendo a primeira lista. Leva até alguns minutos."}
        {data.lastRunAt && n === 0 && "Nenhuma imagem sem uso."}
        {n > 0 && `${imagesText(n)} sem uso, cerca de ${sizeText(data.totalBytes)}`}
      </p>
      {n > 0 && (
        <ul aria-label="Imagens sem uso" className="flex flex-col divide-y divide-border border-y border-border">
          {(all ? data.leftovers : data.leftovers.slice(0, SHORT_LIST)).map((l) => (
            <li key={l.ref} className="flex items-center gap-3 py-2">
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="font-mono text-[0.8125rem] break-all">{shortRef(l.ref)}</span>
                <span className="text-xs text-muted-foreground">
                  {l.bytes > 0 ? sizeText(l.bytes) : "Divide o espaço com outra"}. {when(l)}.
                </span>
              </div>
              {manages && (
                <ConfirmDeleteButton
                  label={`Apagar agora ${shortRef(l.ref)}`}
                  title="Apagar esta imagem agora?"
                  description="O uso é conferido de novo antes. Para voltar a esta versão, será preciso construí-la de novo."
                  confirmLabel="Apagar"
                  disabled={remove.isPending}
                  onConfirm={() => remove.mutate(l.ref)}
                />
              )}
            </li>
          ))}
        </ul>
      )}
      {n > SHORT_LIST && (
        <Button
          variant="ghost"
          size="sm"
          className="self-start pointer-coarse:h-11"
          aria-expanded={all}
          onClick={() => setAll(!all)}
        >
          {all ? "Mostrar menos" : `Mostrar todas as ${n}`}
        </Button>
      )}
    </div>
  )
}
