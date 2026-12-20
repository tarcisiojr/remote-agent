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

/** Botão de ícone com confirmação, para ações que não dá para desfazer; sem `icon`, é uma lixeira. */
export function ConfirmDeleteButton({
  label,
  title,
  description,
  confirmLabel,
  disabled,
  icon = <Trash2Icon />,
  className = "ml-auto",
  onConfirm,
}: {
  /** Nome acessível do botão (ex.: "Apagar blueprint API"). */
  label: string
  title: string
  description: string
  confirmLabel: string
  disabled?: boolean
  icon?: ReactNode
  className?: string
  onConfirm: () => void
}) {
  return (
    <AlertDialog>
      <AlertDialogTrigger
        render={
          <Button
            variant="ghost"
            size="icon-sm"
            className={cn("pointer-coarse:size-11", className)}
            aria-label={label}
            title={label}
            disabled={disabled}
          />
        }
      >
        {icon}
      </AlertDialogTrigger>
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
    </AlertDialog>
  )
}
