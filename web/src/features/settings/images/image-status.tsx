import { useId, useState, type ReactNode } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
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
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type ImageCheck, type ImageSecurity } from "@/lib/api"
import { countsText, day } from "@/lib/image-check"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"
import { LoadError } from "../load-error"
import { SettingsGroupBlock } from "../settings-section"

/** De onde vem o resultado: a base de falhas, a imagem da plataforma e a chave. */
export function ImageStatus() {
  const security = useQuery({ queryKey: queryKeys.imageSecurity, queryFn: () => api.getImageSecurity() })
  return (
    <SettingsGroupBlock title="Verificação e assinatura">
      {security.isPending && <Skeleton className="h-32 w-full" />}
      {security.isError && (
        <LoadError what="a situação das imagens" error={security.error} onRetry={() => void security.refetch()} />
      )}
      {security.data && (
        <dl className="flex flex-col divide-y divide-border border-y border-border text-sm">
          <Item term="Base de falhas">
            <Database {...security.data} />
          </Item>
          <Item term="Imagem da plataforma">
            {flaws(security.data.base)}
            <Note>De onde partem os blueprints. Atualizar a plataforma é o que corrige estas falhas.</Note>
          </Item>
          {security.data.browser && (
            <Item term="Navegador das sandboxes">
              {flaws(security.data.browser)}
              <Note>
                Abre páginas de fora: mantenha-o em dia. As falhas aparecem aqui, mas não o impedem. Construir a imagem
                de novo é o que as corrige.
              </Note>
            </Item>
          )}
          {security.data.webEditor && (
            <Item term="Editor no navegador">
              {flaws(security.data.webEditor)}
              <Note>
                Vem com a plataforma. As falhas aparecem aqui, mas não o impedem. Atualizá-la é o que as corrige.
              </Note>
            </Item>
          )}
          <Item term="Chave de assinatura">
            {security.data.signingKey ? (
              <>
                <span className="font-mono text-xs break-all">{security.data.signingKey}</span>
                <RotateKey />
              </>
            ) : (
              <>
                Sem assinatura
                <Note>A instalação não tem cofre para guardar a chave. O conteúdo ainda é conferido.</Note>
              </>
            )}
          </Item>
        </dl>
      )}
    </SettingsGroupBlock>
  )
}

/** O que se sabe de uma imagem da instalação, cujas falhas vêm todas em `base`. */
const flaws = ({ base, status, reason }: ImageCheck) =>
  countsText(base) ||
  (status === "scanned" ? "Nenhuma falha conhecida" : `Não verificada: ${reason ?? "sem resultado"}`)

function Item({ term, children }: { term: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1 py-3 md:flex-row md:gap-8">
      <dt className="font-medium md:w-48 md:shrink-0">{term}</dt>
      <dd className="flex min-w-0 flex-col items-start gap-1">{children}</dd>
    </div>
  )
}

const Note = ({ children }: { children: ReactNode }) => (
  <span className="max-w-[60ch] text-muted-foreground">{children}</span>
)

function Database({ scanner, dbAt, dbOld, dbError, dbTriedAt }: ImageSecurity) {
  if (!scanner) {
    return (
      <>
        Esta instalação não verifica imagens
        <Note>Elas aparecem como não verificadas. Quem hospeda a plataforma liga o verificador.</Note>
      </>
    )
  }
  return (
    <>
      {dbAt ? `De ${day(dbAt)}` : "Ainda não foi baixada"}
      {dbOld && <Note>Tem mais de 7 dias: até ela ser atualizada, as imagens constam como não verificadas.</Note>}
      {dbError && dbTriedAt && (
        <Note>
          A tentativa de {new Date(dbTriedAt).toLocaleString("pt-BR", { dateStyle: "short", timeStyle: "short" })}{" "}
          falhou: {dbError}.
        </Note>
      )}
    </>
  )
}

function RotateKey() {
  const id = useId()
  const queryClient = useQueryClient()
  const [leaked, setLeaked] = useState(false)
  const rotate = useMutation({
    mutationFn: () => api.rotateSigningKey(leaked),
    onSuccess: async ({ refused }) => {
      toast.success("Chave trocada", {
        description:
          refused > 0
            ? `${refused === 1 ? "1 imagem precisa" : `${refused} imagens precisam`} ser construída${refused === 1 ? "" : "s"} de novo.`
            : "As imagens foram assinadas com a nova.",
      })
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.images }),
        queryClient.invalidateQueries({ queryKey: queryKeys.blueprints }),
      ])
    },
    onError: toastError("Não foi possível trocar a chave"),
  })
  return (
    <AlertDialog onOpenChange={(open) => open && setLeaked(false)}>
      <AlertDialogTrigger
        render={<Button variant="outline" size="sm" className="mt-1 pointer-coarse:h-11" disabled={rotate.isPending} />}
      >
        Trocar a chave
      </AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Trocar a chave que assina as imagens?</AlertDialogTitle>
          <AlertDialogDescription>
            As imagens assinadas com a atual são assinadas com a nova, e nada para de funcionar. A troca fica na
            auditoria.
          </AlertDialogDescription>
        </AlertDialogHeader>
        <Field orientation="horizontal">
          <Checkbox id={id} checked={leaked} onCheckedChange={setLeaked} aria-describedby={`${id}-help`} />
          <FieldContent>
            <FieldLabel htmlFor={id}>A chave atual pode ter vazado</FieldLabel>
            <FieldDescription id={`${id}-help`}>
              Ela deixa de valer agora. Nenhum blueprint ou agente com imagem própria abre sandboxes até ser construído
              de novo.
            </FieldDescription>
          </FieldContent>
        </Field>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancelar</AlertDialogCancel>
          <AlertDialogAction variant={leaked ? "destructive" : "default"} onClick={() => rotate.mutate()}>
            {leaked ? "Trocar e invalidar as imagens" : "Trocar a chave"}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
