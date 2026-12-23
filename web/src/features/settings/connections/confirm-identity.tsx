import type { ReactNode } from "react"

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

/** Pede a confirmação de com o nome de quem os agentes passam a agir. */
export function ConfirmIdentity({
  title,
  message,
  action,
  onCancel,
  onConfirm,
  children,
}: {
  title: string
  /** O que a plataforma respondeu; vazio, nada a confirmar. */
  message: string
  action: string
  onCancel: () => void
  onConfirm: () => void
  children: ReactNode
}) {
  return (
    <AlertDialog open={message !== ""} onOpenChange={(open) => !open && onCancel()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>
            <span className="first-letter:uppercase">{message.replace(/\.$/, "")}</span>. {children}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancelar</AlertDialogCancel>
          <AlertDialogAction onClick={onConfirm}>{action}</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
