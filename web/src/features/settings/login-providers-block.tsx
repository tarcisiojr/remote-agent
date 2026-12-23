import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { PencilIcon, PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { api, type LoginProvider, type LoginProviderInput, type LoginProviderKind } from "@/lib/api"
import { ConfirmDialog } from "./confirm-delete-button"
import { CopyRow } from "./copy-row"
import { providerCopy } from "./duplicate/drafts"
import { DuplicateForm } from "./duplicate/duplicate-form"
import { RowMenu } from "./duplicate/row-menu"
import { useDuplicate } from "./duplicate/use-duplicate"
import { SettingsGroupBlock } from "./settings-section"
import { queryKeys } from "@/lib/query-keys"
import { toastError } from "@/lib/toast-error"

const KINDS: { value: LoginProviderKind; label: string }[] = [
  { value: "google", label: "Google" },
  { value: "oidc", label: "Outro (OpenID Connect)" },
]

/** Separa valores escritos um por linha, com vírgula ou espaço. */
export function parseAllowed(text: string): string[] {
  return text.split(/[\s,;]+/).filter(Boolean)
}

/** Google e outros provedores OpenID Connect aceitos no login. */
export function LoginProvidersBlock({ providers, callbackUrl }: { providers: LoginProvider[]; callbackUrl: string }) {
  const [editing, setEditing] = useState<string | null>(null) // ID, "new" ou nada
  const close = () => setEditing(null)
  const copy = useDuplicate<{ id: string; from: string; draft: LoginProviderInput }>()
  return (
    <SettingsGroupBlock
      title="Provedores"
      action={
        editing !== "new" &&
        !copy.copying && (
          <Button variant="outline" size="sm" className="pointer-coarse:h-11" onClick={() => setEditing("new")}>
            <PlusIcon data-icon="inline-start" />
            Adicionar provedor
          </Button>
        )
      }
    >
      {editing === "new" && <ProviderForm callbackUrl={callbackUrl} onClose={close} />}
      {copy.copying && (
        <DuplicateForm
          key={copy.copying.id}
          from={copy.copying.from}
          note="O client secret não vem junto: informe o da cópia. Ela nasce desligada."
          focus="provider-name"
          onCancel={copy.close}
        >
          <ProviderForm copy={copy.copying.draft} callbackUrl={callbackUrl} onClose={copy.close} />
        </DuplicateForm>
      )}
      {providers.length === 0 && editing !== "new" && (
        <p className="max-w-[65ch] text-sm text-muted-foreground">
          Nenhum provedor cadastrado. Adicione o Google, ou outro serviço compatível com OpenID Connect, como Microsoft
          Entra, Okta ou Keycloak.
        </p>
      )}
      {providers.length > 0 && (
        <ul className="flex flex-col divide-y divide-border border-y border-border">
          {providers.map((p) => (
            <li key={p.id} className="py-2.5">
              {editing === p.id ? (
                <ProviderForm provider={p} callbackUrl={callbackUrl} onClose={close} />
              ) : (
                <ProviderRow
                  provider={p}
                  onEdit={() => {
                    copy.leave()
                    setEditing(p.id)
                  }}
                  onDuplicate={(from) => {
                    close()
                    copy.start({ id: p.id, from: p.name, draft: providerCopy(p, providers) }, from)
                  }}
                />
              )}
            </li>
          ))}
        </ul>
      )}
    </SettingsGroupBlock>
  )
}

function ProviderRow({
  provider,
  onEdit,
  onDuplicate,
}: {
  provider: LoginProvider
  onEdit: () => void
  onDuplicate: (from: HTMLElement | null) => void
}) {
  const queryClient = useQueryClient()
  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.access })
  const toggle = useMutation({
    mutationFn: ({ id, ...rest }: LoginProvider) => api.saveLoginProvider(id, rest),
    onSuccess: refresh,
    onError: toastError(`Não foi possível mudar ${provider.name}`),
  })
  const remove = useMutation({
    mutationFn: () => api.deleteLoginProvider(provider.id),
    onSuccess: refresh,
    onError: toastError("Não foi possível remover"),
  })
  const who = provider.allowed.length ? provider.allowed.join(", ") : "todas as contas do provedor"
  return (
    <div className="flex items-center gap-3">
      <Switch
        aria-label={`Aceitar login com ${provider.name}`}
        checked={toggle.isPending ? toggle.variables.enabled : provider.enabled}
        disabled={toggle.isPending}
        onCheckedChange={(enabled) => toggle.mutate({ ...provider, enabled })}
      />
      <div className="flex min-w-0 flex-1 flex-col">
        <span className="truncate text-sm font-medium">{provider.name}</span>
        <span className="truncate text-xs text-muted-foreground" title={who}>
          Entram: {who}
        </span>
      </div>
      <div className="flex shrink-0 items-center gap-1">
        <Button
          variant="ghost"
          size="icon-sm"
          className="pointer-coarse:size-11"
          aria-label={`Editar ${provider.name}`}
          title="Editar"
          onClick={onEdit}
        >
          <PencilIcon />
        </Button>
        <RowMenu
          name={provider.name}
          removeLabel="Remover"
          removeDisabled={remove.isPending}
          onDuplicate={onDuplicate}
          remove={(open, setOpen) => (
            <ConfirmDialog
              open={open}
              onOpenChange={setOpen}
              title={`Remover ${provider.name}?`}
              description="Quem entra por ele perde o acesso quando a sessão atual vencer. Para cortar na hora, bloqueie a pessoa em Pessoas."
              confirmLabel="Remover"
              onConfirm={() => remove.mutate()}
            />
          )}
        />
      </div>
    </div>
  )
}

function ProviderForm({
  provider,
  copy,
  callbackUrl,
  onClose,
}: {
  provider?: LoginProvider
  copy?: LoginProviderInput
  callbackUrl: string
  onClose: () => void
}) {
  const queryClient = useQueryClient()
  const from = provider ?? copy
  const [form, setForm] = useState(() => ({
    name: from?.name ?? "",
    kind: from?.kind ?? ("google" as LoginProviderKind),
    issuerUrl: from?.issuerUrl ?? "",
    clientId: from?.clientId ?? "",
    clientSecret: "",
    allowed: from?.allowed.join("\n") ?? "",
    adminRole: from?.adminRole ?? "",
    requireAcr: from?.requireAcr.join(" ") ?? "",
    requireAmr: from?.requireAmr.join(" ") ?? "",
  }))
  const set = (patch: Partial<typeof form>) => setForm((f) => ({ ...f, ...patch }))
  const google = form.kind === "google"
  const allowed = parseAllowed(form.allowed)
  const save = useMutation({
    mutationFn: () => {
      const req: LoginProviderInput = {
        ...form,
        name: form.name.trim() || (google ? "Google" : ""),
        issuerUrl: google ? "" : form.issuerUrl.trim(),
        allowed,
        // O Google não declara como a pessoa entrou.
        requireAcr: google ? [] : parseAllowed(form.requireAcr),
        requireAmr: google ? [] : parseAllowed(form.requireAmr),
        enabled: from?.enabled ?? true,
      }
      return api.saveLoginProvider(provider?.id ?? null, req)
    },
    onSuccess: async (saved) => {
      toast.success(`${saved.name} salvo`)
      onClose()
      await queryClient.invalidateQueries({ queryKey: queryKeys.access })
    },
    onError: toastError("Não foi possível salvar o provedor"),
  })
  const ready =
    form.clientId.trim() &&
    (provider || form.clientSecret.trim()) &&
    (google ? allowed.length > 0 : form.name.trim() && form.issuerUrl.trim())
  const nameField = (
    <TextField
      id="provider-name"
      label="Nome no botão de login"
      placeholder="Microsoft"
      value={form.name}
      onChange={(name) => set({ name })}
    />
  )

  return (
    <form
      className="max-w-xl py-1"
      aria-label={provider ? `Editar ${provider.name}` : copy ? "Duplicar provedor" : "Adicionar provedor"}
      onSubmit={(e) => {
        e.preventDefault()
        if (ready) save.mutate()
      }}
    >
      <FieldGroup>
        {/* Na cópia, o nome distingue os dois botões de login, mesmo que ambos sejam do Google. */}
        {copy && nameField}
        {!provider && (
          <Field>
            <FieldLabel htmlFor="provider-kind">Serviço</FieldLabel>
            <Select items={KINDS} value={form.kind} onValueChange={(v) => v && set({ kind: v as LoginProviderKind })}>
              <SelectTrigger id="provider-kind" className="w-full pointer-coarse:h-11">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {KINDS.map((k) => (
                    <SelectItem key={k.value} value={k.value}>
                      {k.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
        )}
        <div className="flex flex-col gap-2 text-sm text-muted-foreground">
          <p>
            {google
              ? "No Google Cloud, em APIs e serviços > Credenciais, crie um ID do cliente OAuth do tipo aplicativo da Web com este URI de redirecionamento:"
              : "No provedor, crie um client confidencial com este endereço de retorno:"}
          </p>
          <CopyRow label="Retorno" value={callbackUrl} />
        </div>
        {!google && (
          <>
            {!copy && nameField}
            <TextField
              id="provider-issuer"
              label="Endereço do provedor (issuer)"
              placeholder="https://login.empresa.com"
              mono
              value={form.issuerUrl}
              onChange={(issuerUrl) => set({ issuerUrl })}
            />
          </>
        )}
        <TextField
          id="provider-client"
          label="Client ID"
          mono
          value={form.clientId}
          onChange={(clientId) => set({ clientId })}
        />
        <TextField
          id="provider-secret"
          label="Client secret"
          type="password"
          mono
          placeholder={provider ? "Deixe vazio para manter o atual" : undefined}
          value={form.clientSecret}
          onChange={(clientSecret) => set({ clientSecret })}
        />
        <Field>
          <FieldLabel htmlFor="provider-allowed">Quem pode entrar</FieldLabel>
          <Textarea
            id="provider-allowed"
            className="font-mono"
            rows={3}
            placeholder={"empresa.com.br\npessoa@parceiro.com"}
            value={form.allowed}
            onChange={(e) => set({ allowed: e.target.value })}
          />
          <FieldDescription>
            Domínios ou e-mails, um por linha.{" "}
            {google
              ? "É obrigatório: sem isso, qualquer conta do Google entraria."
              : "Vazio aceita todas as contas do provedor."}
          </FieldDescription>
        </Field>
        {!google && (
          <TextField
            id="provider-admin"
            label="Papel que vira administrador (opcional)"
            mono
            value={form.adminRole}
            onChange={(adminRole) => set({ adminRole })}
            help="Nome do papel no provedor. Vazio, você define os administradores em Pessoas."
          />
        )}
        {!google && (
          <FieldSet>
            <FieldLegend variant="label">Exigir segundo fator do provedor (opcional)</FieldLegend>
            <FieldDescription>
              Quem entra sem um destes valores no token é recusado. Os nomes mudam de um provedor para outro: consulte a
              documentação do seu, e teste antes de sair desta conta.
            </FieldDescription>
            <TextField
              id="provider-acr"
              label="Níveis aceitos (acr)"
              mono
              placeholder="phr mfa"
              value={form.requireAcr}
              onChange={(requireAcr) => set({ requireAcr })}
              help="Separados por espaço; basta um. A plataforma também os pede ao provedor no login."
            />
            <TextField
              id="provider-amr"
              label="Métodos aceitos (amr)"
              mono
              placeholder="mfa otp hwk"
              value={form.requireAmr}
              onChange={(requireAmr) => set({ requireAmr })}
              help="Separados por espaço; basta um. Com os dois campos preenchidos, valem os dois."
            />
          </FieldSet>
        )}
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={!ready || save.isPending}>
            {save.isPending && <Spinner data-icon="inline-start" />}
            Salvar
          </Button>
          <Button type="button" size="sm" variant="ghost" className="pointer-coarse:h-11" onClick={onClose}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}

export function TextField({
  id,
  label,
  help,
  mono,
  onChange,
  ...input
}: {
  id: string
  label: string
  help?: string
  mono?: boolean
  type?: string
  placeholder?: string
  value: string
  onChange: (value: string) => void
}) {
  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Input
        {...input}
        id={id}
        autoComplete="off"
        autoCapitalize="none"
        className={mono ? "font-mono pointer-coarse:h-11" : "pointer-coarse:h-11"}
        onChange={(e) => onChange(e.target.value)}
      />
      {help && <FieldDescription>{help}</FieldDescription>}
    </Field>
  )
}
