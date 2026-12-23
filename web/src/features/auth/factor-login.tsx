import { useEffect, useRef, useState } from "react"
import { useMutation } from "@tanstack/react-query"

import { Button } from "@/components/ui/button"
import { FieldGroup } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { api, ApiError, type NewFactor } from "@/lib/api"
import { CodeField, codeReady } from "./code-field"
import { FactorSetup } from "./factor-setup"
import { RecoveryCodes } from "./recovery-codes"

/** O que falta para entrar depois da senha certa; com `factor`, ligar o segundo fator que a organização exige. */
export interface LoginStep {
  factor?: NewFactor
  /** Ela já tinha começado a ligá-lo, com outra chave. */
  again?: boolean
}

/** Entra com a senha e diz o que ainda falta. */
export async function enterWithPassword(
  email: string,
  password: string,
  next?: string
): Promise<LoginStep | undefined> {
  try {
    await api.loginWithPassword(email, password, next)
  } catch (err) {
    if (err instanceof ApiError && err.code === "second_factor_required") return {}
    if (err instanceof ApiError && err.code === "second_factor_setup_required") {
      return { factor: await api.startLoginFactor() }
    }
    throw err
  }
}

/** A etapa depois da senha certa. */
export function FactorLogin({
  step,
  onEntered,
  onRestart,
  onHold,
}: {
  step: LoginStep
  onEntered: () => void | Promise<void>
  /** Volta à senha; com motivo, o login à espera acabou. `saved`: a senha nova já foi gravada. */
  onRestart: (reason?: string, saved?: boolean) => void
  onHold?: (held: boolean) => void
}) {
  const [codes, setCodes] = useState<string[]>()
  /** O segundo fator foi ligado, mas o login não terminou. */
  const [again, setAgain] = useState(false)
  const finish = useMutation({
    mutationFn: (code: string) => api.finishLogin(code),
    gcTime: 0, // a resposta traz os códigos de recuperação
    onSuccess: ({ recoveryCodes, loginAgain }) => {
      if (recoveryCodes.length === 0) return onEntered()
      setAgain(!!loginAgain)
      setCodes(recoveryCodes)
    },
    onError: (err) => {
      if (err instanceof ApiError && err.code === "login_step_ended") onRestart(err.message)
    },
  })
  // O login já existe: sem segurar, voltar a esta aba abriria a plataforma e os códigos sumiriam.
  useEffect(() => {
    if (!codes || !onHold) return
    onHold(true)
    return () => onHold(false)
  }, [codes, onHold])

  if (codes) {
    const enter = () => {
      onHold?.(false)
      if (again) onRestart("O segundo fator está ligado. Entre de novo, agora com o código do aplicativo.", true)
      else void onEntered()
    }
    return (
      <RecoveryCodes codes={codes} done={again ? "Já guardei, entrar de novo" : "Já guardei, entrar"} onDone={enter} />
    )
  }
  const state = { pending: finish.isPending, error: finish.error, onConfirm: finish.mutate }
  return step.factor ? (
    <SetupStep {...state} factor={step.factor} again={step.again} onBack={() => onRestart()} />
  ) : (
    <CodeStep {...state} onSwitch={finish.reset} onBack={() => onRestart()} />
  )
}

interface StepProps {
  pending: boolean
  error?: Error | null
  onConfirm: (code: string) => void
  onBack: () => void
}

function CodeStep({ pending, error, onConfirm, onBack, onSwitch }: StepProps & { onSwitch: () => void }) {
  const [code, setCode] = useState("")
  const ready = codeReady(code)
  return (
    <form
      aria-label="Confirmar o segundo fator"
      onSubmit={(e) => {
        e.preventDefault()
        if (ready && !pending) onConfirm(code)
      }}
    >
      <FieldGroup>
        <CodeField
          id="login-code"
          recovery
          autoFocus
          value={code}
          onChange={setCode}
          error={error}
          onSwitch={onSwitch}
        />
        <Button type="submit" className="pointer-coarse:h-11" disabled={!ready || pending}>
          {pending && <Spinner data-icon="inline-start" />}
          Entrar
        </Button>
        <Button type="button" variant="ghost" className="pointer-coarse:h-11" onClick={onBack}>
          Voltar
        </Button>
      </FieldGroup>
    </form>
  )
}

function SetupStep({ factor, onBack, ...state }: StepProps & { factor: NewFactor; again?: boolean }) {
  const title = useRef<HTMLHeadingElement>(null)
  useEffect(() => title.current?.focus(), [])
  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-1">
        <h2 ref={title} tabIndex={-1} className="text-sm font-semibold outline-none">
          Ligue o segundo fator para entrar
        </h2>
        <p className="text-sm text-muted-foreground">
          A organização o exige das contas com senha. Você faz isto uma vez, e depois digita um código a cada login.
        </p>
      </div>
      <FactorSetup {...state} factor={factor} confirmLabel="Ligar e entrar" onCancel={onBack} />
    </div>
  )
}
