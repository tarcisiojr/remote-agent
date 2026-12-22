import { useId, useState, type ReactNode } from "react"

import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import type { AuthorshipPolicy, SessionMode } from "@/lib/api"
import { AUTHORSHIP_EXAMPLES } from "@/lib/authorship"

const LINK = (
  <>
    <span className="underline underline-offset-4">Acompanhar a sessão do agente</span> (pede o login de quem é dono
    dela)
  </>
)

/** Como ficam um commit, um MR e um comentário com as opções em vigor. */
export function AuthorshipPreview({ policy }: { policy: AuthorshipPolicy }) {
  const id = useId()
  const [mode, setMode] = useState<SessionMode>("autonomous")
  const example = AUTHORSHIP_EXAMPLES[mode]
  return (
    <section aria-labelledby={id} className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4 id={id} className="text-sm font-medium">
          Prévia
        </h4>
        <ToggleGroup
          aria-label="Quem trabalhou"
          variant="outline"
          size="sm"
          spacing={0}
          value={[mode]}
          onValueChange={(next: string[]) => next[0] && setMode(next[0] as SessionMode)}
        >
          <ToggleGroupItem value="autonomous" className="px-3 pointer-coarse:h-11">
            Agente sozinho
          </ToggleGroupItem>
          <ToggleGroupItem value="assisted" className="px-3 pointer-coarse:h-11">
            Com a pessoa
          </ToggleGroupItem>
        </ToggleGroup>
      </div>
      <dl className="divide-y divide-border rounded-md border border-border">
        <Sample title="Commit">
          <pre className="font-mono text-xs leading-5 break-words whitespace-pre-wrap">
            {[
              "fix: corrigir o login com senha expirada",
              ...(policy.commit.value ? ["", ...example.trailers] : []),
            ].join("\n")}
          </pre>
        </Sample>
        <Sample title="MR ou PR">
          <Published
            text="Corrige o login de quem tem a senha expirada."
            below={[policy.mergeRequest.value && example.footer, policy.sessionLink.value && LINK]}
          />
          {policy.label.value && (
            <p className="text-xs break-words text-muted-foreground">
              Label: <span className="font-mono text-foreground">{policy.label.value}</span>
            </p>
          )}
        </Sample>
        <Sample title="Comentário">
          <Published text="O erro só acontece com a senha expirada?" below={[policy.comment.value && example.footer]} />
        </Sample>
      </dl>
    </section>
  )
}

function Sample({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1.5 px-3 py-2.5">
      <dt className="text-xs font-medium text-muted-foreground">{title}</dt>
      <dd className="flex min-w-0 flex-col gap-2 text-sm">{children}</dd>
    </div>
  )
}

/** O texto do agente e, abaixo da linha, o que a plataforma acrescenta. */
function Published({ text, below }: { text: string; below: ReactNode[] }) {
  const lines = below.filter(Boolean)
  return (
    <>
      <p>{text}</p>
      {lines.length > 0 && (
        <div className="flex flex-col gap-1 border-t border-border pt-2">
          {lines.map((line, i) => (
            <p key={i}>{line}</p>
          ))}
        </div>
      )}
    </>
  )
}
