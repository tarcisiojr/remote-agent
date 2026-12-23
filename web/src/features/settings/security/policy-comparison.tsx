import { useEffect, useId, useRef, type ReactNode } from "react"
import { ArrowRightIcon, ChevronRightIcon, LockIcon, PencilIcon, TriangleAlertIcon } from "lucide-react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Spinner } from "@/components/ui/spinner"
import type { PolicyChange, PolicyComparison } from "@/lib/api"
import { describeRule } from "@/lib/policy-rules"

const rules = (n: number) => (n === 1 ? "1 regra" : `${n} regras`)
const valueOf = (rule: string, value: unknown) => describeRule(rule).value(value as never)

interface PolicyComparisonViewProps {
  /** Do perfil ou do arquivo. */
  name: string
  result: PolicyComparison
  /** As regras mudaram depois da comparação: não dá mais para aplicá-la. */
  stale: boolean
  busy: boolean
  applying: boolean
  onApply: () => void
  onAgain: () => void
  onClose: () => void
}

/** O que muda ao aplicar um perfil ou arquivo, com o que abre à frente. */
export function PolicyComparisonView({
  name,
  result,
  stale,
  busy,
  applying,
  onApply,
  onAgain,
  onClose,
}: PolicyComparisonViewProps) {
  const id = useId()
  const title = useRef<HTMLHeadingElement>(null)
  useEffect(() => title.current?.focus(), [])
  const { changes, kept, same } = result
  const of = (direction: PolicyChange["direction"]) => changes.filter((c) => c.direction === direction)
  const [loosened, tightened, changed] = [of("loosened"), of("tightened"), of("changed")]
  return (
    <section aria-labelledby={id} className="flex flex-col gap-4 rounded-lg border border-border p-4">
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
      />
      <Changes
        title="Ficam mais fechadas"
        icon={<LockIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />}
        changes={tightened}
        closing
      />
      <Changes
        title="Mudam, sem abrir nem fechar"
        icon={<PencilIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />}
        changes={changed}
      />
      {kept.length > 0 && (
        <Folded title={`Ficam como estão: ${rules(kept.length)}, sem valor no ${name}`}>
          <dl className="flex flex-col gap-2 text-sm">
            {kept.map(({ rule, value }) => (
              <div key={rule} className="flex flex-wrap gap-x-2">
                <dt>{describeRule(rule).label}:</dt>
                <dd className="text-muted-foreground">{valueOf(rule, value)}</dd>
              </div>
            ))}
          </dl>
        </Folded>
      )}
      <Folded title="O que isto não cobre">
        <ul className="flex max-w-[65ch] list-disc flex-col gap-1 pl-4 text-sm text-muted-foreground">
          <li>
            O que depende da instalação: destinos de rede, repositórios liberados, endereços dos webhooks, tempos e
            limites, e formas de entrar.
          </li>
          <li>As regras de cada time. Elas continuam valendo, e só fecham mais.</li>
          <li>Os webhooks da organização e as chaves que as pessoas guardaram nas variáveis delas.</li>
          <li>A proteção de branch do servidor de código e a revisão de uma pessoa, que nenhum perfil substitui.</li>
        </ul>
      </Folded>
      {stale && (
        <Alert>
          <TriangleAlertIcon aria-hidden />
          <AlertTitle>As regras mudaram depois desta comparação</AlertTitle>
          <AlertDescription>Nada foi aplicado. Compare de novo para ver o que muda agora.</AlertDescription>
        </Alert>
      )}
      <div className="flex flex-wrap gap-2">
        {stale ? (
          <Button size="sm" className="pointer-coarse:h-11" disabled={busy} onClick={onAgain}>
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
  closing,
}: {
  title: string
  icon: ReactNode
  changes: PolicyChange[]
  /** Diz o que acontece com o que já está ligado ou compartilhado. */
  closing?: boolean
}) {
  if (changes.length === 0) return null
  return (
    <div className="flex flex-col gap-1">
      <h5 className="flex items-center gap-2 text-sm font-medium">
        {icon}
        {title} ({changes.length})
      </h5>
      <ul className="flex flex-col divide-y divide-border">
        {changes.map(({ rule, from, to }) => {
          const { label, closing: effect } = describeRule(rule)
          return (
            <li key={rule} className="flex flex-col gap-1 py-2 md:flex-row md:justify-between md:gap-8">
              <div className="flex max-w-[60ch] min-w-0 flex-col gap-0.5">
                <p className="text-sm">{label}</p>
                {closing && effect && <p className="text-sm text-muted-foreground">{effect}</p>}
              </div>
              <p className="flex min-w-0 flex-wrap items-center gap-x-1.5 self-start text-sm break-words md:w-64 md:shrink-0">
                <span className="text-muted-foreground">{valueOf(rule, from)}</span>
                <ArrowRightIcon aria-label="passa a" className="size-3.5 shrink-0 text-muted-foreground" />
                <span className="font-medium">{valueOf(rule, to)}</span>
              </p>
            </li>
          )
        })}
      </ul>
    </div>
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
