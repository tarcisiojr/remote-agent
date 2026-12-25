import { useEffect, useId, useRef, type ReactNode } from "react"
import { ArrowRightIcon, ChevronRightIcon, LockIcon, PencilIcon, TriangleAlertIcon } from "lucide-react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Spinner } from "@/components/ui/spinner"
import type { PolicyChange, PolicyComparison } from "@/lib/api"
import { describeRule, openingOf } from "@/lib/policy-rules"

const rules = (n: number) => (n === 1 ? "1 regra" : `${n} regras`)
const valueOf = (rule: string, value: unknown) => describeRule(rule).value(value as never)

const ENDED = {
  stale: {
    title: "As regras mudaram depois desta comparação",
    text: "Esta tentativa não foi aplicada. Compare de novo para ver o que muda agora.",
  },
  unconfirmed: {
    title: "Não foi possível confirmar se as regras mudaram",
    text: "A resposta não chegou. Compare de novo: se nada mais aparecer para mudar, elas foram aplicadas.",
  },
  factor: {
    title: "Ligue antes o seu segundo fator",
    text: "Estas regras o exigem de você, e a plataforma não as aplica enquanto você não tiver um. Ligue o seu e compare de novo.",
  },
}

/** Os blueprints em uso que as regras novas deixariam sem sandboxes novas. */
const blocked = (n: number) =>
  n === 1
    ? "1 blueprint em uso deixa de abrir sandboxes novas, pela imagem que tem hoje."
    : `${n} blueprints em uso deixam de abrir sandboxes novas, pelas imagens que têm hoje.`

interface PolicyComparisonViewProps {
  /** Do perfil ou do arquivo. */
  name: string
  result: PolicyComparison
  /** O que há hoje nesta instalação que o fechamento de uma regra alcança, pelo nome dela. */
  inUse: Record<string, string | undefined>
  /** Por que não dá mais para aplicar esta comparação. */
  ended?: keyof typeof ENDED
  busy: boolean
  applying: boolean
  onApply: () => void
  onAgain: () => void
  onClose: () => void
  /** Leva a onde se liga o segundo fator. */
  onOpenFactor: () => void
}

/** O que muda ao aplicar um perfil ou arquivo, com o que abre à frente. */
export function PolicyComparisonView({
  name,
  result,
  inUse,
  ended,
  busy,
  applying,
  onApply,
  onAgain,
  onClose,
  onOpenFactor,
}: PolicyComparisonViewProps) {
  const id = useId()
  const title = useRef<HTMLHeadingElement>(null)
  useEffect(() => title.current?.focus(), [])
  const { changes, kept, stricter, same, blockedBlueprints } = result
  const of = (direction: PolicyChange["direction"]) => changes.filter((c) => c.direction === direction)
  const [loosened, tightened, changed] = [of("loosened"), of("tightened"), of("changed")]
  return (
    <section aria-labelledby={id} className="@container flex flex-col gap-4 rounded-lg border border-border p-4">
      <div className="flex flex-col gap-1">
        <h4 id={id} ref={title} tabIndex={-1} className="text-sm font-semibold break-words outline-none">
          {changes.length === 0 ? `${name}: nada muda` : `${name}: ${rules(changes.length)} para mudar`}
        </h4>
        {same > 0 && <p className="text-sm text-muted-foreground">{rules(same)} já com o mesmo valor.</p>}
      </div>
      <Changes
        title="Ficam mais abertas"
        icon={<TriangleAlertIcon aria-hidden className="size-4 shrink-0 text-destructive" />}
        changes={loosened}
        effect={({ rule, from, to }) => openingOf(rule, to, from)}
      />
      <Changes
        title="Ficam mais fechadas"
        icon={<LockIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />}
        changes={tightened}
        effect={({ rule }) => describeRule(rule).closing}
        note={blockedBlueprints > 0 ? blocked(blockedBlueprints) : undefined}
        inUse={inUse}
      />
      <Changes
        title="Mudam, sem um lado claro"
        icon={<PencilIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />}
        changes={changed}
        effect={({ rule }) => describeRule(rule).changing}
      />
      {kept.length > 0 && (
        <Folded title={`Ficam como estão: ${rules(kept.length)}, sem valor no ${name}`}>
          <Values of={kept} />
        </Folded>
      )}
      {stricter.length > 0 && (
        <Folded
          title={`Ficam como estão: ${rules(stricter.length)}, já mais ${stricter.length === 1 ? "fechada" : "fechadas"} que no ${name}`}
        >
          <Values of={stricter} />
        </Folded>
      )}
      <Folded title="O que isto não cobre">
        <ul className="flex max-w-[65ch] list-disc flex-col gap-1 pl-4 text-sm text-muted-foreground">
          <li>
            O que depende da instalação: destinos de rede, repositórios liberados, endereços dos webhooks, tempos e
            limites, e formas de entrar.
          </li>
          <li>
            As regras de cada time. Elas continuam valendo e só fecham mais, menos na identificação do agente no git: se
            a organização deixa, cada time escolhe a dele.
          </li>
          <li>Os webhooks da organização e as chaves que as pessoas guardaram nas variáveis delas.</li>
          <li>A proteção de branch do servidor de código e a revisão de uma pessoa, que nenhum perfil substitui.</li>
        </ul>
      </Folded>
      {ended && (
        <Alert>
          <TriangleAlertIcon aria-hidden />
          <AlertTitle>{ENDED[ended].title}</AlertTitle>
          <AlertDescription>{ENDED[ended].text}</AlertDescription>
        </Alert>
      )}
      <div className="flex flex-wrap gap-2">
        {ended === "factor" && (
          <Button size="sm" className="pointer-coarse:h-11" onClick={onOpenFactor}>
            Ligar o segundo fator
          </Button>
        )}
        {ended ? (
          <Button
            size="sm"
            variant={ended === "factor" ? "outline" : "default"}
            className="pointer-coarse:h-11"
            disabled={busy}
            onClick={onAgain}
          >
            Comparar de novo
          </Button>
        ) : (
          changes.length > 0 && (
            <Button
              size="sm"
              variant={loosened.length > 0 ? "destructive" : "default"}
              className="pointer-coarse:h-11"
              disabled={busy}
              onClick={onApply}
            >
              {applying && <Spinner data-icon="inline-start" />}
              {loosened.length > 0
                ? `Aplicar e abrir ${rules(loosened.length)}`
                : `Aplicar em ${rules(changes.length)}`}
            </Button>
          )
        )}
        <Button size="sm" variant="outline" className="pointer-coarse:h-11" disabled={applying} onClick={onClose}>
          {changes.length > 0 ? "Cancelar" : "Fechar"}
        </Button>
      </div>
    </section>
  )
}

function Changes({
  title,
  icon,
  changes,
  effect,
  note,
  inUse = {},
}: {
  title: string
  icon: ReactNode
  changes: PolicyChange[]
  /** O que a mudança causa. */
  effect: (change: PolicyChange) => string | undefined
  /** O que há hoje nesta instalação que as mudanças do grupo alcançam. */
  note?: string
  inUse?: PolicyComparisonViewProps["inUse"]
}) {
  if (changes.length === 0) return null
  return (
    <div className="flex flex-col gap-1">
      <h5 className="flex items-center gap-2 text-sm font-medium">
        {icon}
        {title} ({changes.length})
      </h5>
      {note && <p className="max-w-[60ch] text-sm font-medium">{note}</p>}
      <ul className="flex flex-col divide-y divide-border">
        {changes.map((change) => {
          const { rule, from, to } = change
          const text = effect(change)
          return (
            <li key={rule} className="grid gap-x-8 gap-y-0.5 py-2 @2xl:grid-cols-[1fr_19rem]">
              <p className="min-w-0 text-sm">{describeRule(rule).label}</p>
              <p className="flex min-w-0 flex-wrap items-center gap-x-1.5 text-sm break-words">
                <span className="text-muted-foreground">{valueOf(rule, from)}</span>
                <ArrowRightIcon aria-label="passa a" className="size-3.5 shrink-0 text-muted-foreground" />
                <span className="font-medium">{valueOf(rule, to)}</span>
              </p>
              {text && <p className="max-w-[60ch] text-sm text-muted-foreground @2xl:col-start-1">{text}</p>}
              {inUse[rule] && <p className="max-w-[60ch] text-sm font-medium @2xl:col-start-1">{inUse[rule]}</p>}
            </li>
          )
        })}
      </ul>
    </div>
  )
}

function Values({ of }: { of: PolicyComparison["kept"] }) {
  return (
    <dl className="flex flex-col gap-2 text-sm">
      {of.map(({ rule, value }) => (
        <div key={rule} className="flex flex-wrap gap-x-2">
          <dt>{describeRule(rule).label}:</dt>
          <dd className="text-muted-foreground">{valueOf(rule, value)}</dd>
        </div>
      ))}
    </dl>
  )
}

function Folded({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Collapsible>
      <CollapsibleTrigger className="group flex w-full items-center gap-2 rounded-md py-1 text-left outline-none hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:min-h-11">
        <ChevronRightIcon
          aria-hidden
          className="size-4 shrink-0 text-muted-foreground transition-transform group-data-panel-open:rotate-90 motion-reduce:transition-none"
        />
        <span className="min-w-0 text-sm font-medium break-words">{title}</span>
      </CollapsibleTrigger>
      <CollapsibleContent className="pt-2 pl-6">{children}</CollapsibleContent>
    </Collapsible>
  )
}
