import { useRef, useState, type RefObject } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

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
import { useHandoff } from "@/features/handoff/use-handoffs"
import { api } from "@/lib/api"
import { monthName } from "@/lib/money"
import { allows } from "@/lib/permissions"
import { queryKeys } from "@/lib/query-keys"
import { runningLimit } from "@/lib/running-limit"
import { availableActions } from "@/lib/sandbox-state"
import { toastError } from "@/lib/toast-error"
import type { SandboxView } from "../sessions/model"
import { RunningLimitDialog } from "./running-limit"

type Action = "suspend" | "resume" | "delete"

/**
 * Suspender, retomar e apagar uma sandbox, com as confirmações. Quem usa põe
 * `dialogs` na tela, fora do menu que se fecha ao escolher. `after` recebe o
 * foco ao confirmar a recuperação, se quem a pediu some da tela com ela.
 */
export function useSandboxActions(sandbox: SandboxView, after?: RefObject<HTMLElement | null>) {
  const recovering = useRef(false)
  const [asking, setAsking] = useState<"recover" | "delete" | null>(null)
  const queryClient = useQueryClient()
  const handoff = useHandoff(sandbox.id, asking === "delete" && allows(sandbox, "sandbox:handoff"))
  const possible = availableActions(sandbox.state)
  const run = useMutation({
    mutationFn: async (action: Action) => {
      if (action === "suspend") {
        await api.suspendSandbox(sandbox.id)
      } else if (action === "resume") {
        await api.resumeSandbox(sandbox.id)
      } else {
        await api.deleteSandbox(sandbox.id)
      }
    },
    onSuccess: (_, action) => {
      if (action === "resume" && sandbox.teamId) void warnOverBudget(sandbox.teamId)
      return queryClient.invalidateQueries({ queryKey: queryKeys.sandboxes })
    },
    onError: (err: Error) => {
      if (!runningLimit(err)) {
        toastError("Não foi possível concluir a ação")(err)
      }
    },
  })
  // Retomar continua possível sem verba, para ninguém perder o trabalho, mas gasta.
  const warnOverBudget = async (teamId: string) => {
    const policy = await queryClient
      .fetchQuery({ queryKey: queryKeys.policyOf(teamId), queryFn: () => api.getPolicy(teamId) })
      .catch(() => null)
    if (policy?.budget) {
      toast.warning(`Retomada. O time já passou do orçamento de ${monthName(policy.budget.month)}`, {
        description: "Salve o que precisa e suspenda a sandbox quando terminar.",
      })
    }
  }
  const close = (open: boolean) => !open && setAsking(null)
  const recoverable = sandbox.loss === "container" || sandbox.loss === "home"

  return {
    /** As ações que o estado aceita, para quem pudesse tudo. */
    possible,
    /** As que esta pessoa pode fazer. */
    actions: possible.filter((a) => allows(sandbox, `sandbox:${a}`)),
    pending: run.isPending,
    suspend: () => run.mutate("suspend"),
    /** Se o ambiente se perdeu, conta antes o que não volta. */
    resume: () => {
      recovering.current = false
      if (recoverable) {
        setAsking("recover")
      } else {
        run.mutate("resume")
      }
    },
    askDelete: () => setAsking("delete"),
    dialogs: (
      <>
        <RunningLimitDialog
          label={sandbox.label}
          limit={runningLimit(run.error)}
          pending={run.isPending}
          onFreed={() => run.mutate("resume")}
          onClose={run.reset}
        />

        <AlertDialog open={asking === "recover"} onOpenChange={close}>
          <AlertDialogContent finalFocus={() => (recovering.current && after?.current) || true}>
            <AlertDialogHeader>
              <AlertDialogTitle>Recriar o ambiente de {sandbox.label}?</AlertDialogTitle>
              <AlertDialogDescription>
                {recoverText(sandbox)} O que foi instalado fora do workspace, como pacotes do sistema, se perdeu. A
                imagem, os recursos e os segredos serão os de agora.
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>Cancelar</AlertDialogCancel>
              <AlertDialogAction
                onClick={() => {
                  recovering.current = true
                  setAsking(null)
                  run.mutate("resume")
                }}
              >
                Recriar e retomar
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>

        <AlertDialog open={asking === "delete"} onOpenChange={close}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>Apagar {sandbox.label}?</AlertDialogTitle>
              <AlertDialogDescription>
                {deleteText(sandbox)} Seu login no Claude Code continua valendo nas outras sandboxes.
                {handoff.data?.offer && ` A oferta do trabalho a ${handoff.data.offer.name} é cancelada.`}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>Cancelar</AlertDialogCancel>
              <AlertDialogAction variant="destructive" onClick={() => run.mutate("delete")}>
                Apagar sandbox
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </>
    ),
  }
}

/** O começo de provider.ErrVolumeDoubt, que o servidor põe em lastError. */
const volumeInDoubt = "não dá para saber se o volume é o original"

function recoverText({ loss, lastError }: SandboxView): string {
  if (lastError?.includes(volumeInDoubt)) {
    return `A plataforma não sabe se o workspace guardado é o original. Se retomar, a sandbox pode abrir com o que houver nele, mesmo vazio${
      loss === "home" ? ", e as conversas se perderam" : ", e as conversas podem não voltar"
    }. Peça antes a quem administra para conferir.`
  }
  return loss === "home"
    ? "O código do workspace volta como estava, mas as conversas se perderam."
    : "O código do workspace e as conversas voltam como estavam."
}

function deleteText({ loss, saveWip }: SandboxView): string {
  if (loss === "workspace") {
    return "A plataforma não acha o código dela. Se ele puder estar em outra máquina, confira antes com quem administra. Apagar tira a sandbox da lista, com o que sobrou."
  }
  // Sem o ambiente, não há quem envie as mudanças antes.
  return `As sessões e o workspace desta sandbox serão apagados. ${
    saveWip && !loss
      ? "As mudanças não commitadas são enviadas antes a um branch do repositório."
      : "Commits e mudanças que você não enviou ao repositório (git push) serão perdidos."
  }`
}
