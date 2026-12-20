import { toast } from "sonner"

/** Trata a falha de uma ação: diz o que não deu certo e o motivo. */
export function toastError(title: string) {
  return (err: Error) => {
    toast.error(title, { description: err.message })
  }
}
