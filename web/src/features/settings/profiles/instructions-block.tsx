import { useState } from "react"
import { useMutation } from "@tanstack/react-query"
import { toast } from "sonner"

import { Markdown } from "@/components/markdown"
import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Textarea } from "@/components/ui/textarea"
import { api, type Profile } from "@/lib/api"
import { INSTRUCTIONS_EXAMPLE, INSTRUCTIONS_FILE, savedBy } from "@/lib/profiles"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { SettingsGroupBlock } from "../settings-section"
import { ItemHistory } from "./item-history"
import { NewerVersion } from "./newer-version"
import { useRefreshProfiles } from "./use-refresh-profiles"

const MAX_CHARS = 16000

/** As instruções de um perfil: ler, escrever com pré-visualização e voltar versões. */
export function InstructionsBlock({ level, profile }: { level: string; profile: Profile }) {
  const [draft, setDraft] = useState<string | null>(null)
  const refresh = useRefreshProfiles()
  const item = profile.instructions
  const text = item?.files?.[INSTRUCTIONS_FILE] ?? ""
  const remove = useMutation({
    mutationFn: () => api.saveInstructions(level, "", item?.version ?? 0),
    onSuccess: refresh,
    onError: toastError("Não foi possível apagar as instruções"),
  })
  return (
    <SettingsGroupBlock
      title="Instruções"
      action={
        profile.canEdit &&
        draft === null && (
          <Button
            variant={item ? "outline" : "default"}
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => setDraft(text)}
          >
            {item ? "Editar" : "Escrever"}
          </Button>
        )
      }
    >
      {draft !== null && (
        <InstructionsForm
          level={level}
          initial={draft}
          version={item?.version ?? 0}
          onReload={() => setDraft(null)}
          onClose={() => setDraft(null)}
        />
      )}
      {draft === null && !item && (
        <div className="flex flex-col items-start gap-3">
          <p className="max-w-[65ch] text-sm text-muted-foreground">
            {profile.canEdit
              ? "Nenhuma instrução ainda. Escreva aqui o que você repete em todo pedido, em frases curtas. Por exemplo:"
              : "Nenhuma instrução neste perfil."}
          </p>
          {profile.canEdit && (
            <>
              <Markdown text={INSTRUCTIONS_EXAMPLE} className="rounded-md bg-muted/50 px-3 py-2.5" />
              <Button
                variant="outline"
                size="sm"
                className="pointer-coarse:h-11"
                onClick={() => setDraft(INSTRUCTIONS_EXAMPLE)}
              >
                Começar por este exemplo
              </Button>
            </>
          )}
        </div>
      )}
      {draft === null && item && (
        <>
          <Markdown text={text} />
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <p className="text-xs text-muted-foreground first-letter:uppercase">{savedBy(item)}</p>
            {profile.canEdit && (
              <ConfirmDeleteButton
                label="Apagar as instruções"
                title="Apagar as instruções deste perfil?"
                description="As versões guardadas vão junto. As sandboxes ligadas ficam como estão até receberem o perfil novo."
                confirmLabel="Apagar"
                disabled={remove.isPending}
                onConfirm={() => remove.mutate()}
              />
            )}
          </div>
          <ItemHistory item={item} canEdit={profile.canEdit} />
        </>
      )}
    </SettingsGroupBlock>
  )
}

function InstructionsForm({
  level,
  initial,
  version,
  onReload,
  onClose,
}: {
  level: string
  initial: string
  version: number
  onReload: () => void
  onClose: () => void
}) {
  const refresh = useRefreshProfiles()
  const [text, setText] = useState(initial)
  // A versão de quando a edição começou: outra pessoa pode salvar no meio.
  const [base] = useState(version)
  const save = useMutation({
    mutationFn: () => api.saveInstructions(level, text.trim(), base),
    onSuccess: async () => {
      await refresh()
      toast.success("Instruções salvas", { description: "Valem para as sandboxes que ligarem a partir de agora." })
      onClose()
    },
    onError: async (err) => {
      toastError("Não foi possível salvar as instruções")(err)
      await refresh()
    },
  })
  const outdated = version !== base
  return (
    <form
      aria-label="Instruções do perfil"
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault()
        if (text.trim() && !outdated) save.mutate()
      }}
    >
      <Tabs defaultValue="write">
        <TabsList>
          <TabsTrigger value="write" className="px-3 pointer-coarse:h-11">
            Escrever
          </TabsTrigger>
          <TabsTrigger value="preview" className="px-3 pointer-coarse:h-11">
            Pré-visualizar
          </TabsTrigger>
        </TabsList>
        <TabsContent value="write">
          <Textarea
            aria-label="Instruções em Markdown"
            autoFocus
            className="max-h-[60vh] min-h-48 font-mono leading-5"
            maxLength={MAX_CHARS}
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
        </TabsContent>
        <TabsContent value="preview" className="min-h-48 rounded-md border border-border px-3 py-2.5">
          {text.trim() ? <Markdown text={text} /> : <p className="text-muted-foreground">Nada escrito ainda.</p>}
        </TabsContent>
      </Tabs>
      <p className="max-w-[65ch] text-xs text-muted-foreground">
        Markdown, até {MAX_CHARS.toLocaleString("pt-BR")} caracteres. Quanto mais curto, melhor o agente segue. Não
        escreva senhas nem tokens: use as variáveis de ambiente.
      </p>
      <div className="flex flex-wrap items-center gap-2">
        <Button
          type="submit"
          size="sm"
          className="pointer-coarse:h-11"
          disabled={!text.trim() || outdated || save.isPending}
        >
          {save.isPending && <Spinner data-icon="inline-start" />}
          Salvar
        </Button>
        <Button type="button" variant="ghost" size="sm" className="pointer-coarse:h-11" onClick={onClose}>
          Cancelar
        </Button>
        {outdated && <NewerVersion onLoad={onReload} />}
      </div>
    </form>
  )
}
