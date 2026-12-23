import { useRef, useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ShieldCheckIcon, ShieldOffIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { CodeField, codeReady, isCodeError } from "@/features/auth/code-field"
import { FactorSetup } from "@/features/auth/factor-setup"
import { PasswordInput } from "@/features/auth/password-input"
import { RecoveryCodes } from "@/features/auth/recovery-codes"
import { api, type NewFactor, type SecondFactor } from "@/lib/api"
import { queryKeys } from "@/lib/query-keys"
import { SettingsGroupBlock } from "./settings-section"

/** O que a pessoa pediu para fazer. */
type Task = "setup" | "codes" | "disable"

const OTHERS_OUT = "Os outros navegadores em que você entrou serão desconectados"

const TASKS: Record<Task, { about: string; confirm: string; destructive?: boolean }> = {
  setup: { about: `Confirme que é você. ${OTHERS_OUT} quando o segundo fator for ligado.`, confirm: "Continuar" },
  codes: { about: "Os códigos de recuperação que você tem hoje deixam de valer.", confirm: "Gerar códigos novos" },
  disable: {
    about: "A senha volta a bastar para entrar na sua conta. Os códigos de recuperação deixam de valer.",
    confirm: "Desligar",
    destructive: true,
  },
}

const DATE = new Intl.DateTimeFormat("pt-BR", { dateStyle: "long" })

/** O segundo fator da própria conta: ligar, trocar de aplicativo, códigos novos e desligar. */
export function SecondFactorBlock({ hasTokens }: { hasTokens: boolean }) {
  const queryClient = useQueryClient()
  const { data, error, refetch } = useQuery({ queryKey: queryKeys.secondFactor, queryFn: () => api.getSecondFactor() })
  const [task, setTask] = useState<Task>()
  const [factor, setFactor] = useState<NewFactor>()
  const [codes, setCodes] = useState<string[]>()
  /** Uma chave já apareceu aqui: a próxima é outra. */
  const [keyShown, setKeyShown] = useState(false)
  const block = useRef<HTMLDivElement>(null)
  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.secondFactor })
  const close = () => {
    setTask(undefined)
    if (factor) setKeyShown(true)
    setFactor(undefined)
    setCodes(undefined)
    block.current?.focus()
  }

  let content: ReactNode
  if (codes) {
    content = <RecoveryCodes codes={codes} done="Já guardei" onDone={close} />
  } else if (factor) {
    content = (
      <ConfirmFactor
        factor={factor}
        again={keyShown}
        replacing={!!data?.enabled}
        hasTokens={hasTokens}
        onCancel={close}
        onDone={(recoveryCodes) => {
          setKeyShown(false)
          setFactor(undefined)
          setCodes(recoveryCodes)
          void refresh()
        }}
      />
    )
  } else if (task) {
    content = (
      <ProveForm
        key={task}
        task={task}
        withCode={!!data?.enabled}
        onCancel={close}
        onProven={async (password, code) => {
          if (task === "setup") return setFactor(await api.startSecondFactor(password, code))
          if (task === "codes") setCodes((await api.renewRecoveryCodes(password, code)).recoveryCodes)
          else {
            await api.disableSecondFactor(password, code)
            toast.success("Segundo fator desligado")
            close()
          }
          void refresh()
        }}
      />
    )
  } else if (data) {
    content = <Status factor={data} onTask={setTask} />
  } else if (error) {
    content = (
      <div role="alert" className="flex flex-col items-start gap-3 text-sm">
        <p className="text-destructive">{error.message}</p>
        <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => void refetch()}>
          Tentar de novo
        </Button>
      </div>
    )
  } else {
    content = <Skeleton className="h-16 max-w-sm" />
  }
  return (
    <div ref={block} tabIndex={-1} className="outline-none">
      <SettingsGroupBlock title="Segundo fator">{content}</SettingsGroupBlock>
    </div>
  )
}

function Status({ factor, onTask }: { factor: SecondFactor; onTask: (task: Task) => void }) {
  const { enabled, since, recoveryLeft, required } = factor
  if (!enabled) {
    return (
      <div className="flex max-w-[65ch] flex-col items-start gap-3 text-sm">
        <p className="flex items-center gap-2">
          <ShieldOffIcon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
          Desligado
        </p>
        <p className="text-muted-foreground">
          Com ele, entrar pede a senha e um código que muda a cada 30 segundos no seu celular. Quem descobrir a senha
          não entra só com ela.
        </p>
        <Button size="sm" className="pointer-coarse:h-11" onClick={() => onTask("setup")}>
          Ligar segundo fator
        </Button>
      </div>
    )
  }
  return (
    <div className="flex max-w-[65ch] flex-col items-start gap-3 text-sm">
      <div className="flex flex-col gap-1">
        <p className="flex items-center gap-2">
          <ShieldCheckIcon aria-hidden className="size-4 shrink-0 text-primary" />
          Ligado{since && ` desde ${DATE.format(new Date(since))}`}
        </p>
        <p className={recoveryLeft > 2 ? "text-muted-foreground" : undefined}>{recoveryText(recoveryLeft)}</p>
        {required && <p className="text-muted-foreground">A organização o exige da sua conta, e ele não desliga.</p>}
      </div>
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => onTask("setup")}>
          Trocar de aplicativo
        </Button>
        <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => onTask("codes")}>
          Gerar códigos de recuperação
        </Button>
        {!required && (
          <Button variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={() => onTask("disable")}>
            Desligar
          </Button>
        )}
      </div>
    </div>
  )
}

function recoveryText(left: number): string {
  if (left === 0)
    return "Você não tem mais códigos de recuperação. Gere outros: sem eles, perder o celular tranca a conta."
  const text = left === 1 ? "Resta 1 código de recuperação." : `Restam ${left} códigos de recuperação.`
  return `${text} ${left > 2 ? "Não guardou? Gere outros." : "Gere outros antes que acabem."}`
}

/** Pede a senha e, se já houver segundo fator, o código dele. */
function ProveForm({
  task,
  withCode,
  onProven,
  onCancel,
}: {
  task: Task
  withCode: boolean
  onProven: (password: string, code: string) => Promise<void>
  onCancel: () => void
}) {
  const [password, setPassword] = useState("")
  const [code, setCode] = useState("")
  const { confirm, destructive } = TASKS[task]
  const about =
    task === "setup" && withCode
      ? `Confirme que é você. ${OTHERS_OUT} quando a troca terminar, e os códigos de recuperação que você tem hoje deixam de valer.`
      : TASKS[task].about
  const prove = useMutation({ mutationFn: () => onProven(password, code) })
  const codeFailed = withCode && isCodeError(prove.error)
  const ready = password && (!withCode || codeReady(code))
  return (
    <form
      className="max-w-sm"
      aria-label={confirm}
      onSubmit={(e) => {
        e.preventDefault()
        if (ready && !prove.isPending) prove.mutate()
      }}
    >
      <FieldGroup>
        <p className="text-sm text-muted-foreground">{about}</p>
        <Field>
          <FieldLabel htmlFor="factor-password">Sua senha</FieldLabel>
          <PasswordInput
            id="factor-password"
            autoComplete="current-password"
            autoFocus
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </Field>
        {withCode && (
          <CodeField
            id="factor-current"
            recovery
            value={code}
            onChange={setCode}
            error={codeFailed ? prove.error : undefined}
            onSwitch={prove.reset}
          />
        )}
        {prove.error && !codeFailed && (
          <FieldError className="first-letter:uppercase">{prove.error.message}</FieldError>
        )}
        <div className="flex gap-2">
          <Button
            type="submit"
            size="sm"
            variant={destructive ? "destructive" : "default"}
            className="pointer-coarse:h-11"
            disabled={!ready || prove.isPending}
          >
            {prove.isPending && <Spinner data-icon="inline-start" />}
            {confirm}
          </Button>
          <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onCancel}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}

function ConfirmFactor({
  factor,
  again,
  replacing,
  hasTokens,
  onDone,
  onCancel,
}: {
  factor: NewFactor
  again: boolean
  replacing: boolean
  hasTokens: boolean
  onDone: (recoveryCodes: string[]) => void
  onCancel: () => void
}) {
  const queryClient = useQueryClient()
  const [revokeTokens, setRevokeTokens] = useState(false)
  const confirm = useMutation({
    mutationFn: (code: string) => api.confirmSecondFactor(code, revokeTokens),
    gcTime: 0, // a resposta traz os códigos de recuperação
    onSuccess: ({ recoveryCodes }) => {
      if (revokeTokens) void queryClient.invalidateQueries({ queryKey: queryKeys.apiTokens })
      toast.success(replacing ? "Segundo fator trocado" : "Segundo fator ligado", {
        description: "Os outros navegadores em que você entrou foram desconectados.",
      })
      onDone(recoveryCodes)
    },
  })
  return (
    <FactorSetup
      factor={factor}
      again={again}
      confirmLabel={replacing ? "Trocar" : "Ligar"}
      pending={confirm.isPending}
      error={confirm.error}
      onConfirm={confirm.mutate}
      onCancel={onCancel}
    >
      {hasTokens && (
        <Field orientation="horizontal">
          <Checkbox id="factor-revoke-tokens" checked={revokeTokens} onCheckedChange={setRevokeTokens} />
          <FieldContent>
            <FieldLabel htmlFor="factor-revoke-tokens">Apagar também os meus tokens de API</FieldLabel>
            <FieldDescription>
              Um token criado antes continua valendo sem código. Marque se outra pessoa pode ter criado um com a sua
              senha.
            </FieldDescription>
          </FieldContent>
        </Field>
      )}
    </FactorSetup>
  )
}
