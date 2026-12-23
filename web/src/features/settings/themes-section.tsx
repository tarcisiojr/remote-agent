import { useEffect, useRef, useState } from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { UploadIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { FieldError } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, type OrgTheme } from "@/lib/api"
import { applyThemeCss } from "@/lib/org-theme"
import { ConfirmDeleteButton } from "./confirm-delete-button"
import { LoadError } from "./load-error"
import { SettingsSection } from "./settings-section"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

/** Instala, pré-visualiza e ativa os temas da empresa (só administradores). */
export function ThemesSection() {
  const queryClient = useQueryClient()
  const fileRef = useRef<HTMLInputElement>(null)
  const list = useQuery({
    queryKey: queryKeys.themes,
    queryFn: () => api.listThemes(),
  })
  const [previewing, setPreviewingState] = useState<string | null>(null)
  const previewingRef = useRef(false)
  const active = list.data?.find((t) => t.active)

  const setPreviewing = (id: string | null) => {
    previewingRef.current = id !== null
    setPreviewingState(id)
  }

  // Sair desta seção encerra a prévia. Só ao desmontar: limpar a cada
  // troca reaplicaria o tema ativo por cima da prévia seguinte.
  useEffect(
    () => () => {
      if (previewingRef.current) void applyThemeCss(api.themeCssUrl(null))
    },
    []
  )

  const install = useMutation({
    mutationFn: async (file: File) => api.installTheme(await file.text()),
    onSuccess: async ({ theme, ignored }) => {
      toast.success(`Tema "${theme.title}" instalado`, {
        description: ignored.length
          ? `Variáveis sem uso na plataforma foram ignoradas: ${ignored.slice(0, 5).join(", ")}${ignored.length > 5 ? "…" : ""}.`
          : "Veja a prévia antes de ativar para todos.",
      })
      await queryClient.invalidateQueries({ queryKey: queryKeys.themes })
    },
  })
  const activate = useMutation({
    mutationFn: (id: string | null) => api.activateTheme(id),
    onSuccess: async () => {
      setPreviewing(null)
      await applyThemeCss(api.themeCssUrl(null))
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: queryKeys.themes }),
        queryClient.invalidateQueries({ queryKey: queryKeys.productName }),
      ])
    },
    onError: toastError("Não foi possível trocar o tema"),
  })
  const remove = useMutation({
    mutationFn: (id: string) => api.deleteTheme(id),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.themes }),
    onError: toastError("Não foi possível remover o tema"),
  })

  const togglePreview = async (theme: OrgTheme) => {
    if (previewing === theme.id) {
      setPreviewing(null)
      await applyThemeCss(api.themeCssUrl(null))
    } else if (await applyThemeCss(api.themeCssUrl(theme.id))) {
      setPreviewing(theme.id)
    } else {
      toast.error("Não foi possível carregar a prévia")
    }
  }

  return (
    <SettingsSection
      id="theme"
      title="Tema"
      description="Cores, cantos e nome do produto para toda a empresa, no formato de tema do shadcn (JSON). Temas com contraste insuficiente são recusados."
    >
      {list.isPending && <Skeleton className="h-16 w-full max-w-xl" />}
      {list.isError && <LoadError what="os temas" error={list.error} onRetry={() => void list.refetch()} />}
      {list.isSuccess && (
        <ul className="flex max-w-xl flex-col divide-y divide-border border-y border-border">
          <li className="flex min-h-11 items-center gap-2 py-1.5">
            <span className="text-sm">Padrão da plataforma</span>
            {active ? (
              <Button
                variant="outline"
                size="sm"
                className="ml-auto pointer-coarse:h-11"
                disabled={activate.isPending}
                onClick={() => activate.mutate(null)}
              >
                Voltar ao padrão
              </Button>
            ) : (
              <Badge className="ml-auto">ativo</Badge>
            )}
          </li>
          {list.data.map((t) => (
            <li key={t.id} className="flex min-h-11 items-center gap-2 py-1.5">
              <span className="min-w-0 truncate text-sm">{t.title}</span>
              {t.version && <span className="font-mono text-xs text-muted-foreground">{t.version}</span>}
              {t.active ? (
                <Badge className="ml-auto">ativo</Badge>
              ) : (
                <div className="ml-auto flex shrink-0 items-center gap-1">
                  <Button
                    variant="ghost"
                    size="sm"
                    className="pointer-coarse:h-11"
                    aria-pressed={previewing === t.id}
                    onClick={() => void togglePreview(t)}
                  >
                    {previewing === t.id ? "Sair da prévia" : "Prévia"}
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    className="pointer-coarse:h-11"
                    disabled={activate.isPending}
                    onClick={() => activate.mutate(t.id)}
                  >
                    Ativar para todos
                  </Button>
                  <ConfirmDeleteButton
                    label={`Remover tema ${t.title}`}
                    title={`Remover ${t.title}?`}
                    description="Para usar este tema de novo será preciso instalar o arquivo outra vez."
                    confirmLabel="Remover"
                    disabled={remove.isPending || previewing === t.id}
                    onConfirm={() => remove.mutate(t.id)}
                  />
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      <div className="flex max-w-xl flex-col items-start gap-2">
        <input
          ref={fileRef}
          type="file"
          accept="application/json,.json"
          aria-label="Arquivo do tema"
          className="hidden"
          onChange={(e) => {
            const file = e.target.files?.[0]
            e.target.value = ""
            if (file) install.mutate(file)
          }}
        />
        <Button
          size="sm"
          className="pointer-coarse:h-11"
          disabled={install.isPending}
          onClick={() => fileRef.current?.click()}
        >
          {install.isPending ? <Spinner data-icon="inline-start" /> : <UploadIcon data-icon="inline-start" />}
          Instalar tema
        </Button>
        {install.isError && <FieldError>{install.error.message}</FieldError>}
      </div>
    </SettingsSection>
  )
}
