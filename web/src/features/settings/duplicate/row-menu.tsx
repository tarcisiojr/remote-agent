import { useRef, useState, type ReactElement } from "react"
import { CopyIcon, EllipsisIcon, Trash2Icon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"

/** Duplicar, numa linha com lugar para o botão; com `text`, entre botões de texto. */
export function DuplicateButton({
  name,
  text,
  disabled,
  onDuplicate,
}: {
  name: string
  text?: boolean
  disabled?: boolean
  onDuplicate: (from: HTMLElement) => void
}) {
  return (
    <Button
      type="button"
      variant="ghost"
      size={text ? "sm" : "icon-sm"}
      className={text ? "pointer-coarse:h-11" : "pointer-coarse:size-11"}
      aria-label={`Duplicar ${name}`}
      title={text ? undefined : "Duplicar"}
      disabled={disabled}
      onClick={(e) => onDuplicate(e.currentTarget)}
    >
      <CopyIcon data-icon={text && "inline-start"} />
      {text && "Duplicar"}
    </Button>
  )
}

/**
 * Duplicar e apagar num menu só, para a linha não ganhar mais um ícone. Quem não
 * pode apagar vê o botão de duplicar.
 */
export function RowMenu({
  name,
  removeLabel = "Apagar",
  removeDisabled,
  duplicateDisabled,
  onDuplicate,
  remove,
}: {
  name: string
  /** "Apagar" ou "Remover", como a lista já diz. */
  removeLabel?: string
  removeDisabled?: boolean
  duplicateDisabled?: boolean
  onDuplicate: (from: HTMLElement | null) => void
  /** O diálogo que confirma; sem ele, a pessoa não pode apagar. */
  remove?: (open: boolean, onOpenChange: (open: boolean) => void) => ReactElement
}) {
  const trigger = useRef<HTMLButtonElement>(null)
  // O formulário da cópia recebe o foco; o menu, ao fechar, não o traz de volta.
  const duplicating = useRef(false)
  const [removing, setRemoving] = useState(false)
  if (!remove) return <DuplicateButton name={name} disabled={duplicateDisabled} onDuplicate={onDuplicate} />
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              ref={trigger}
              variant="ghost"
              size="icon-sm"
              className="pointer-coarse:size-11"
              aria-label={`Mais ações de ${name}`}
              title="Mais ações"
            />
          }
        >
          <EllipsisIcon />
        </DropdownMenuTrigger>
        <DropdownMenuContent
          align="end"
          className="w-40"
          finalFocus={() => {
            const moved = duplicating.current
            duplicating.current = false
            return !moved
          }}
        >
          <DropdownMenuItem
            className="pointer-coarse:min-h-11"
            disabled={duplicateDisabled}
            onClick={() => {
              duplicating.current = true
              onDuplicate(trigger.current)
            }}
          >
            <CopyIcon />
            Duplicar
          </DropdownMenuItem>
          <DropdownMenuItem
            variant="destructive"
            className="pointer-coarse:min-h-11"
            disabled={removeDisabled}
            onClick={() => setRemoving(true)}
          >
            <Trash2Icon />
            {removeLabel}
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {remove(removing, setRemoving)}
    </>
  )
}
