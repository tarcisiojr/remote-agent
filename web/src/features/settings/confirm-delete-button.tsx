import { Trash2Icon } from "lucide-react"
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
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"

interface ConfirmProps {
  title: string
  description: string
  confirmLabel: string
  onConfirm: () => void
}

/** Botão com confirmação, para ações que não dá para desfazer; sem `icon`, é uma lixeira. */
export function ConfirmDeleteButton({
  label,
  disabled,
  icon = <Trash2Icon />,
  text,
  className = "ml-auto",
  ...confirm
}: ConfirmProps & {
  /** Nome acessível do botão (ex.: "Apagar blueprint API"). */
  label: string
  disabled?: boolean
  icon?: ReactNode
  /** Texto ao lado do ícone; sem ele, só o ícone aparece. */
  text?: string
  className?: string
}) {
  return (
    <AlertDialog>
      <AlertDialogTrigger
        render={
          <Button
            variant="ghost"
            size={text ? "sm" : "icon-sm"}
            className={cn(text ? "pointer-coarse:h-11" : "pointer-coarse:size-11", className)}
            aria-label={label}
            title={label}
            disabled={disabled}
          />
        }
      >
        {icon}
        {text}
      </AlertDialogTrigger>
      <ConfirmContent {...confirm} />
    </AlertDialog>
  )
}

/** A mesma confirmação, aberta por outro controle, como um item de menu. */
export function ConfirmDialog({
  open,
  onOpenChange,
  ...confirm
}: ConfirmProps & { open: boolean; onOpenChange: (open: boolean) => void }) {
  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <ConfirmContent {...confirm} />
    </AlertDialog>
  )
}

function ConfirmContent({ title, description, confirmLabel, onConfirm }: ConfirmProps) {
  return (
    <AlertDialogContent>
      <AlertDialogHeader>
        <AlertDialogTitle>{title}</AlertDialogTitle>
        <AlertDialogDescription>{description}</AlertDialogDescription>
      </AlertDialogHeader>
      <AlertDialogFooter>
        <AlertDialogCancel>Cancelar</AlertDialogCancel>
        <AlertDialogAction variant="destructive" onClick={onConfirm}>
          {confirmLabel}
        </AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  )
}
