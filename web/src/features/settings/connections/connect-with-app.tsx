import type { ReactNode } from "react"
import { ExternalLinkIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import type { AppOption } from "@/lib/api"
import { hostOf, SCM, type ScmProvider } from "@/lib/scm"

const ASKS: Record<ScmProvider, ReactNode> = {
  gitlab: (
    <>
      O GitLab vai pedir <code className="font-mono">api</code>, para abrir MRs, comentar e mover cartões, e{" "}
      <code className="font-mono">write_repository</code>, para clonar e enviar branches.
    </>
  ),
  github:
    "O GitHub mostra as permissões do App. Os agentes só alcançam os repositórios a que você tem acesso e em que o App está instalado.",
}

/** O que a pessoa autoriza na página do servidor, e onde instalar o GitHub App. */
export function AppAccess({ app }: { app: AppOption }) {
  return (
    <div className="flex flex-col items-start gap-1 text-sm text-muted-foreground">
      <p>
        Você autoriza na página de <span className="font-mono">{hostOf(app.baseUrl)}</span> e volta para cá, sem copiar
        token. {ASKS[app.provider]} O acesso dura pouco, e a plataforma o renova.
      </p>
      {app.installUrl && (
        <a
          href={app.installUrl}
          target="_blank"
          rel="noreferrer"
          className="inline-flex items-center gap-1 text-[0.8rem] font-medium text-primary underline-offset-4 hover:underline pointer-coarse:min-h-11"
        >
          Instalar o App ou escolher repositórios
          <ExternalLinkIcon aria-hidden className="size-3.5" />
          <span className="sr-only">(abre em outra aba)</span>
        </a>
      )}
    </div>
  )
}

/** Sai da plataforma para o servidor de código. */
export function AuthorizeButton({
  provider,
  label = `Conectar no ${SCM[provider].name}`,
  pending,
  ...button
}: {
  provider: ScmProvider
  label?: string
  pending: boolean
} & Pick<React.ComponentProps<typeof Button>, "variant" | "onClick" | "type">) {
  return (
    <Button size="sm" className="pointer-coarse:h-11" type="button" disabled={pending} {...button}>
      {pending && <Spinner data-icon="inline-start" />}
      {label}
    </Button>
  )
}
