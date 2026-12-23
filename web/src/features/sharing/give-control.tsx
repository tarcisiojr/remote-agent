import { useId, useState } from "react"
import { KeyboardIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Field, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import type { SessionShare } from "@/lib/api"
import { formatDuration } from "@/lib/duration"
import { driveTimes } from "@/lib/sharing"
import { useGiveControl } from "./use-sharing"

/** Dá o controle da sessão a quem a acompanha, depois de dizer o que isso significa. */
export function GiveControl({
  sandboxId,
  session,
  share,
  max,
  idle,
  blocked,
  onGiven,
}: {
  sandboxId: string
  session: string
  share: SessionShare
  /** O maior prazo da política, em segundos. */
  max: number
  /** Quanto o dono pode ficar sem usar a plataforma, em segundos. */
  idle: number
  /** Por que não dá agora; vazio, dá. */
  blocked: string
  onGiven: () => void
}) {
  const id = useId()
  const [asking, setAsking] = useState(false)
  const times = driveTimes(max)
  const [seconds, setSeconds] = useState(times.proposed)
  const give = useGiveControl(sandboxId, session)
  const { name } = share
  if (blocked) {
    return <p className="basis-full text-xs text-muted-foreground">{blocked}</p>
  }
  const confirm = () =>
    give.mutate(
      { share, seconds: Math.min(seconds, max) },
      {
        onSuccess: () => {
          setAsking(false)
          toast.success(`${name} já pode assumir o controle`)
          onGiven()
        },
      }
    )
  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="basis-full pointer-coarse:h-11"
        aria-label={`Dar o controle a ${name}`}
        onClick={() => setAsking(true)}
      >
        <KeyboardIcon data-icon="inline-start" />
        Dar o controle
      </Button>
      <AlertDialog open={asking} onOpenChange={setAsking}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Dar o controle a {name}?</AlertDialogTitle>
            <AlertDialogDescription>
              {name} vai digitar neste terminal como se fosse você. Pode ler tudo o que ele lê, inclusive senhas e
              chaves, e publicar com as suas contas.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <ul className="flex list-disc flex-col gap-1.5 pl-4 text-sm text-pretty text-muted-foreground">
            <li>Digite no terminal para retomar na hora.</li>
            <li>
              Fique por perto: fechar a sessão, ou passar {formatDuration(idle)} sem usar a plataforma, encerra o
              controle.
            </li>
            <li>O que já tiver chegado ao terminal não se desfaz.</li>
            <li>Os próximos commits e MRs desta sandbox dizem que {name} também a conduziu.</li>
          </ul>
          <Field>
            <FieldLabel htmlFor={id}>Por quanto tempo</FieldLabel>
            <OptionSelect
              id={id}
              options={times.options}
              value={String(Math.min(seconds, max))}
              onChange={(v) => setSeconds(Number(v))}
            />
          </Field>
          <AlertDialogFooter>
            <AlertDialogCancel className="pointer-coarse:h-11">Cancelar</AlertDialogCancel>
            <AlertDialogAction className="pointer-coarse:h-11" disabled={give.isPending} onClick={confirm}>
              {give.isPending && <Spinner data-icon="inline-start" />}
              Dar o controle
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
