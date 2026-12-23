import { useEffect, useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CircleAlertIcon, ClockIcon, LogInIcon } from "lucide-react"

import { Brand } from "@/components/brand"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, ApiError, type LoginOptions } from "@/lib/api"
import { API_BASE } from "@/lib/api/http-api"
import { rememberPlace } from "@/lib/session-link"
import { enterWithPassword, FactorLogin, type LoginStep } from "./factor-login"
import { loginErrorMessage } from "./login-error"
import { MIN_PASSWORD, PasswordInput } from "./password-input"
import { useProductName } from "./use-product-name"
import { queryKeys } from "@/lib/query-keys"

/** Entrada da plataforma, com as formas de login que o administrador ligou. */
export function LoginScreen({
  ended,
  onHold,
}: {
  /** A pessoa estava usando a plataforma, e o login acabou. */
  ended?: boolean
  onHold?: (held: boolean) => void
}) {
  useEffect(() => rememberPlace(window.location.hash), [])
  const productName = useProductName()
  const [error] = useState(() => loginErrorMessage(window.location.search))
  // Sem isso, recarregar a página repetiria um erro antigo.
  useEffect(() => {
    if (error) window.history.replaceState(null, "", window.location.pathname + window.location.hash)
  }, [error])

  return (
    <main className="flex min-h-svh items-center justify-center p-6">
      <div className="flex w-full max-w-sm flex-col gap-6">
        <div className="flex flex-col gap-2">
          <h1 className="text-lg">
            <Brand name={productName} markClassName="size-8 -ml-[5px]" />
          </h1>
          <p className="text-sm text-muted-foreground">Seus agentes de código rodando em ambientes da empresa.</p>
        </div>
        {ended && (
          <Alert role="status">
            <ClockIcon />
            <AlertTitle>Seu login acabou</AlertTitle>
            <AlertDescription>
              Os agentes e os terminais continuam nas sandboxes. Depois de entrar, você volta para onde estava.
            </AlertDescription>
          </Alert>
        )}
        {error && (
          <Alert variant="destructive">
            <CircleAlertIcon />
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        <LoginForms onHold={onHold} />
      </div>
    </main>
  )
}

/** As formas de entrar. */
export function LoginForms({
  onEntered,
  onHold,
  otherTab,
}: {
  onEntered?: () => void
  /** Avisa quando há algo na tela que ainda não pode sair dela. */
  onHold?: (held: boolean) => void
  /** O provedor abre em outra aba: esta tem algo que não pode se perder. */
  otherTab?: boolean
}) {
  const options = useQuery({ queryKey: queryKeys.loginOptions, queryFn: () => api.getLoginOptions() })
  /** A senha já valeu: as outras formas de entrar saem da frente. */
  const [finishing, setFinishing] = useState(false)
  return (
    <div className="flex flex-col gap-6">
      {options.isPending && <Skeleton className="h-9 w-full" />}
      {options.isError && (
        <div role="alert" className="flex flex-col items-start gap-3 text-sm">
          <p className="text-destructive">{options.error.message}</p>
          <Button variant="outline" className="pointer-coarse:h-11" onClick={() => void options.refetch()}>
            Tentar de novo
          </Button>
        </div>
      )}
      {options.data?.local && <PasswordForm onEntered={onEntered} onHold={onHold} onStep={setFinishing} />}
      {options.data && !finishing && <ProviderLinks options={options.data} otherTab={otherTab} />}
    </div>
  )
}

function ProviderLinks({ options, otherTab }: { options: LoginOptions; otherTab?: boolean }) {
  const links = options.providers.map((p) => ({
    label: `Entrar com ${p.name}`,
    href: `${API_BASE}/auth/login?provider=${encodeURIComponent(p.id)}`,
  }))
  if (options.sso) {
    links.unshift({ label: "Entrar com SSO", href: `${API_BASE}/auth/login` })
  }
  if (links.length === 0) {
    return null
  }
  return (
    <div className="flex flex-col gap-2">
      {options.local && <p className="text-xs text-muted-foreground">Ou use uma conta que você já tem:</p>}
      {links.map((l, i) => (
        <Button
          key={l.href}
          nativeButton={false}
          render={otherTab ? <a href={l.href} target="_blank" rel="noopener" /> : <a href={l.href} />}
          variant={options.local || i > 0 ? "outline" : "default"}
          className="pointer-coarse:h-11"
        >
          <LogInIcon data-icon="inline-start" />
          <span className="truncate">{l.label}</span>
          {otherTab && <span className="sr-only">(abre em outra aba)</span>}
        </Button>
      ))}
      {otherTab && (
        <p className="text-xs text-muted-foreground">O provedor abre em outra aba. Depois de entrar, volte a esta.</p>
      )}
    </div>
  )
}

function PasswordForm({
  onEntered,
  onHold,
  onStep,
}: {
  onEntered?: () => void
  onHold?: (held: boolean) => void
  /** A senha estava certa e falta o segundo fator, ou voltou-se dele à senha. */
  onStep: (finishing: boolean) => void
}) {
  const queryClient = useQueryClient()
  const [email, setEmail] = useState("")
  const [password, setPassword] = useState("")
  const [next, setNext] = useState("")
  const [mustChange, setMustChange] = useState(false)
  const [step, setStep] = useState<LoginStep>()
  const [ended, setEnded] = useState<string>()
  /** Voltou-se do segundo fator: o foco vai à senha. */
  const [returned, setReturned] = useState(false)
  /** Uma chave já apareceu: a próxima é outra. */
  const keyShown = useRef(false)
  const enter = async () => {
    await queryClient.invalidateQueries({ queryKey: queryKeys.me })
    onEntered?.()
  }
  const login = useMutation({
    mutationFn: () => enterWithPassword(email.trim(), password, mustChange ? next : undefined),
    gcTime: 0, // a resposta pode trazer a chave do segundo fator
    onMutate: () => setEnded(undefined),
    onSuccess: (left) => {
      if (!left) return enter()
      setStep({ ...left, again: keyShown.current })
      if (left.factor) keyShown.current = true
      onStep(true)
    },
    onError: (err) => {
      if (err instanceof ApiError && err.code === "password_change_required") setMustChange(true)
    },
  })
  const changing = login.error instanceof ApiError && login.error.code === "password_change_required"
  const error = login.error && !changing ? login.error.message : ended
  const ready = email.trim() && password && (!mustChange || next.length >= MIN_PASSWORD)

  if (step) {
    return (
      <FactorLogin
        step={step}
        onHold={onHold}
        onEntered={enter}
        onRestart={(reason, saved) => {
          // A senha nova só é gravada no fim: quem a escolhia recomeça com a provisória.
          if (!mustChange || saved) setPassword("")
          setNext("")
          setMustChange(false)
          setEnded(reason)
          setStep(undefined)
          setReturned(true)
          onStep(false)
        }}
      />
    )
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        if (ready && !login.isPending) login.mutate()
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor="login-email">E-mail</FieldLabel>
          <Input
            id="login-email"
            type="email"
            autoComplete="username"
            autoCapitalize="none"
            className="pointer-coarse:h-11"
            value={email}
            readOnly={mustChange}
            onChange={(e) => setEmail(e.target.value)}
          />
        </Field>
        {mustChange ? (
          <Field>
            <FieldLabel htmlFor="login-new-password">Nova senha</FieldLabel>
            <PasswordInput
              id="login-new-password"
              autoComplete="new-password"
              autoFocus
              value={next}
              onChange={(e) => setNext(e.target.value)}
            />
            <FieldDescription>
              É o seu primeiro acesso com esta senha. Escolha outra, com pelo menos {MIN_PASSWORD} caracteres.
            </FieldDescription>
          </Field>
        ) : (
          <Field>
            <FieldLabel htmlFor="login-password">Senha</FieldLabel>
            <PasswordInput
              id="login-password"
              autoComplete="current-password"
              autoFocus={returned}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </Field>
        )}
        {error && <FieldError className="first-letter:uppercase">{error}</FieldError>}
        <Button type="submit" className="pointer-coarse:h-11" disabled={!ready || login.isPending}>
          {login.isPending && <Spinner data-icon="inline-start" />}
          {mustChange ? "Salvar e entrar" : "Entrar"}
        </Button>
      </FieldGroup>
    </form>
  )
}
