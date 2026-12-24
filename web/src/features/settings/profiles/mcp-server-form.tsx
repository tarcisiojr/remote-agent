import { useState } from "react"
import { useMutation } from "@tanstack/react-query"
import { CircleAlertIcon, PlusIcon, XIcon } from "lucide-react"
import { toast } from "sonner"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { api, ApiError, type McpAuth, type McpServer } from "@/lib/api"
import { sameServer } from "@/lib/mcp-servers"
import { toastError } from "@/lib/toast-error"
import { CopyRow } from "../copy-row"
import { NewerVersion } from "./newer-version"
import { useRefreshProfiles } from "./use-refresh-profiles"

interface McpServerFormProps {
  level: string
  /** O servidor a editar; sem ele, cadastra um. */
  server?: McpServer
  /** As ferramentas que o último teste achou. */
  offered?: string[]
  /** As regras aceitam o login de cada pessoa. */
  logins: boolean
  onCancel: () => void
  onSaved: (server: McpServer) => void
}

interface HeaderDraft {
  key: number
  name: string
  value: string
}

const MAX_HEADERS = 8

/** Nome, endereço, credencial e ferramentas permitidas de um servidor MCP. */
export function McpServerForm({ level, server, offered, logins, onCancel, onSaved }: McpServerFormProps) {
  const refresh = useRefreshProfiles()
  const id = server?.id ?? "mcp-new"
  const [name, setName] = useState(server?.name ?? "")
  const [description, setDescription] = useState(server?.description ?? "")
  /** A versão que a pessoa começou a editar: a lista recarrega por baixo. */
  const [version] = useState(server?.version ?? 0)
  const outdated = !!server && server.version !== version
  const [url, setUrl] = useState(server?.url ?? "")
  const [tools, setTools] = useState(server?.tools.join("\n") ?? "")
  const [headers, setHeaders] = useState<HeaderDraft[]>(
    (server?.auth === "headers" ? server.headers : ["Authorization"]).map((n, key) => ({ key, name: n, value: "" }))
  )
  const [auth, setAuth] = useState<McpAuth>(server?.auth ?? "headers")
  const oauth = auth === "oauth"
  const [scopes, setScopes] = useState(server?.scopes.join(" ") ?? "")
  const [clientId, setClientId] = useState(server?.clientId ?? "")
  const [clientSecret, setClientSecret] = useState("")
  // Para outro endereço ou outro client, o login aprovado e as conexões não servem.
  const drops = !!server?.issuer && (server.url !== url.trim() || !oauth || (server.clientId ?? "") !== clientId.trim())
  // O segredo guardado só serve ao mesmo client, no mesmo endereço.
  const sameClient = !!server?.hasSecret && server.clientId === clientId.trim()
  const lostSecret = sameClient && (!server.ready || server.url !== url.trim())
  const change = (key: number, to: Partial<HeaderDraft>) =>
    setHeaders(headers.map((h) => (h.key === key ? { ...h, ...to } : h)))
  // O valor guardado só serve ao servidor para o qual foi escrito.
  const same = !!server && server.ready && sameServer(server.url, url)
  const kept = (h: HeaderDraft) => same && server.headers.some((n) => n === h.name.trim())
  const save = useMutation({
    mutationFn: () => {
      const req = {
        name: name.trim(),
        description: description.trim(),
        url: url.trim(),
        auth,
        headers: oauth
          ? []
          : headers.filter((h) => h.name.trim()).map((h) => ({ name: h.name.trim(), value: h.value })),
        scopes: oauth ? scopes.split(/[\s,]+/).filter(Boolean) : [],
        ...(oauth && { clientId: clientId.trim(), ...(clientId.trim() && clientSecret && { clientSecret }) }),
        tools: tools.split(/[\s,]+/).filter(Boolean),
        enabled: server?.enabled ?? true,
        unattended: server?.unattended ?? false,
      }
      return server ? api.updateMcpServer(server.id, { ...req, version }) : api.createMcpServer(level, req)
    },
    onSuccess: async (saved) => {
      await refresh()
      toast.success(`Servidor ${saved.name} salvo`, {
        description:
          saved.auth === "oauth" && !saved.issuer
            ? "Teste para conferir e aprovar o endereço de login."
            : "Vale para as sandboxes que ligarem a partir de agora. Teste para ver as ferramentas.",
      })
      onSaved(saved)
    },
    onError: async (err) => {
      toastError("Não foi possível salvar o servidor")(err)
      // Se outra pessoa salvou antes, a lista nova diz isso no formulário.
      if (err instanceof ApiError && err.status === 409) await refresh()
    },
  })
  return (
    <form
      aria-label={server ? `Editar ${server.name}` : "Novo servidor MCP"}
      className="max-w-xl"
      onSubmit={(e) => {
        e.preventDefault()
        if (!save.isPending && !outdated) save.mutate()
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel htmlFor={`${id}-name`}>Nome</FieldLabel>
          <Input
            id={`${id}-name`}
            autoFocus
            required
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
            maxLength={32}
            pattern="[a-z0-9]+(-[a-z0-9]+)*"
            title="Letras minúsculas, números e hífens"
            placeholder="documentacao"
            aria-describedby={`${id}-name-about`}
            className="max-w-sm font-mono pointer-coarse:h-11"
            value={name}
            onChange={(e) => setName(e.target.value)}
          />
          <FieldDescription id={`${id}-name-about`}>
            Como o agente o chama. Letras minúsculas, números e hífens.
          </FieldDescription>
        </Field>
        <Field>
          <FieldLabel htmlFor={`${id}-description`}>Descrição</FieldLabel>
          <Input
            id={`${id}-description`}
            required
            autoComplete="off"
            maxLength={300}
            placeholder="Busca na documentação interna. Use antes de propor uma integração."
            aria-describedby={`${id}-description-about`}
            className="pointer-coarse:h-11"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
          <FieldDescription id={`${id}-description-about`}>
            O agente a lê. Diga para que serve e quando usar.
          </FieldDescription>
        </Field>
        <Field>
          <FieldLabel htmlFor={`${id}-url`}>Endereço</FieldLabel>
          <Input
            id={`${id}-url`}
            type="url"
            required
            autoComplete="off"
            spellCheck={false}
            pattern="[hH][tT][tT][pP][sS]://.+"
            title="Um endereço que começa com https://"
            placeholder="https://mcp.example.com/mcp"
            aria-describedby={`${id}-url-about`}
            className="font-mono pointer-coarse:h-11"
            value={url}
            onChange={(e) => setUrl(e.target.value)}
          />
          <FieldDescription id={`${id}-url-about`}>
            Precisa ser https, com o destino liberado em Rede. Não ponha uma credencial aqui.
          </FieldDescription>
        </Field>
        <Field>
          <FieldLabel htmlFor={`${id}-auth`}>Credencial</FieldLabel>
          <OptionSelect
            id={`${id}-auth`}
            describedBy={`${id}-auth-about`}
            options={[
              { value: "headers", label: "Fixa, em cabeçalhos" },
              {
                value: "oauth",
                label: "A conta de cada pessoa (OAuth)",
                unavailable: logins ? undefined : "as regras não aceitam",
              },
            ]}
            value={auth}
            onChange={(v) => setAuth(v as McpAuth)}
          />
          <FieldDescription id={`${id}-auth-about`}>
            {oauth
              ? "Cada pessoa entra com a própria conta, e os agentes dela agem no servidor em nome dela."
              : "A mesma para todas as sandboxes que recebem o servidor."}
          </FieldDescription>
        </Field>
        {oauth && (
          <>
            <Field>
              <FieldLabel htmlFor={`${id}-scopes`}>Permissões (opcional)</FieldLabel>
              <Input
                id={`${id}-scopes`}
                autoComplete="off"
                autoCapitalize="off"
                spellCheck={false}
                aria-describedby={`${id}-scopes-about`}
                className="font-mono pointer-coarse:h-11"
                value={scopes}
                onChange={(e) => setScopes(e.target.value)}
              />
              <FieldDescription id={`${id}-scopes-about`}>
                Os scopes a pedir no login, separados por espaço. Vazio pede os que o servidor indicar.
              </FieldDescription>
            </Field>
            <FieldSet className="min-w-0">
              <FieldLegend variant="label">Client informado à mão (opcional)</FieldLegend>
              <FieldDescription>
                Só é preciso se o servidor de login não cadastra a plataforma sozinho: o teste diz.{" "}
                {server?.callbackUrl
                  ? "Cadastre-a lá com este endereço de retorno, que é só deste servidor."
                  : "O endereço de retorno a cadastrar lá aparece aqui depois de salvar."}
              </FieldDescription>
              {server?.callbackUrl && <CopyRow label="Retorno" value={server.callbackUrl} />}
              <div className="grid gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor={`${id}-client`}>Client ID</FieldLabel>
                  <Input
                    id={`${id}-client`}
                    autoComplete="off"
                    spellCheck={false}
                    className="font-mono pointer-coarse:h-11"
                    value={clientId}
                    onChange={(e) => setClientId(e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor={`${id}-secret`}>Client secret</FieldLabel>
                  <Input
                    id={`${id}-secret`}
                    type="password"
                    autoComplete="off"
                    disabled={!clientId.trim()}
                    required={lostSecret}
                    aria-describedby={lostSecret ? `${id}-secret-about` : undefined}
                    placeholder={sameClient && !lostSecret ? "Guardado; escreva para trocar" : ""}
                    className="font-mono pointer-coarse:h-11"
                    value={clientSecret}
                    onChange={(e) => setClientSecret(e.target.value)}
                  />
                  {lostSecret && (
                    <FieldDescription id={`${id}-secret-about`}>
                      {server.ready
                        ? "O guardado era do endereço de antes: informe de novo."
                        : "O de antes não está guardado: informe de novo."}
                    </FieldDescription>
                  )}
                </Field>
              </div>
            </FieldSet>
          </>
        )}
        {!oauth && (
          <FieldSet>
            <FieldLegend variant="label">Cabeçalhos com a credencial</FieldLegend>
            <FieldDescription>
              {server && !same
                ? "O endereço é de outro servidor, ou a credencial não está guardada: informe todos os valores."
                : "O valor vai para o cofre e não aparece de novo. Se for um token, costuma começar com Bearer."}
            </FieldDescription>
            <ul className="flex flex-col gap-3">
              {headers.map((h, i) => (
                <li key={h.key} className="grid grid-cols-[1fr_auto] items-center gap-2 sm:grid-cols-[1fr_1.5fr_auto]">
                  <Input
                    aria-label={`Nome do cabeçalho ${i + 1}`}
                    required
                    autoComplete="off"
                    spellCheck={false}
                    placeholder="X-Api-Key"
                    className="font-mono pointer-coarse:h-11"
                    value={h.name}
                    onChange={(e) => change(h.key, { name: e.target.value })}
                  />
                  <Input
                    aria-label={`Valor do cabeçalho ${i + 1}`}
                    type="password"
                    required={!kept(h)}
                    autoComplete="off"
                    placeholder={kept(h) ? "Guardado; escreva para trocar" : "Bearer …"}
                    className="font-mono max-sm:order-last max-sm:col-span-2 pointer-coarse:h-11"
                    value={h.value}
                    onChange={(e) => change(h.key, { value: e.target.value })}
                  />
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    className="pointer-coarse:size-11"
                    aria-label={`Tirar o cabeçalho ${h.name || i + 1}`}
                    onClick={() => setHeaders(headers.filter((x) => x.key !== h.key))}
                  >
                    <XIcon />
                  </Button>
                </li>
              ))}
            </ul>
            {headers.length < MAX_HEADERS && (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="-ml-2.5 self-start pointer-coarse:h-11"
                onClick={() =>
                  setHeaders([...headers, { key: Math.max(-1, ...headers.map((h) => h.key)) + 1, name: "", value: "" }])
                }
              >
                <PlusIcon data-icon="inline-start" />
                {headers.length === 0 ? "Incluir um cabeçalho" : "Outro cabeçalho"}
              </Button>
            )}
          </FieldSet>
        )}
        <Field>
          <FieldLabel htmlFor={`${id}-tools`}>Só estas ferramentas (opcional)</FieldLabel>
          <Textarea
            id={`${id}-tools`}
            spellCheck={false}
            autoCapitalize="off"
            rows={3}
            aria-describedby={`${id}-tools-about`}
            className="max-h-60 font-mono"
            value={tools}
            onChange={(e) => setTools(e.target.value)}
          />
          <FieldDescription id={`${id}-tools-about`}>
            Uma por linha. Vazio libera todas, inclusive as que o servidor criar depois.
          </FieldDescription>
          {!!offered?.length && (
            <div>
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="pointer-coarse:h-11"
                onClick={() => setTools(offered.join("\n"))}
              >
                Preencher com as do teste
              </Button>
            </div>
          )}
        </Field>
        {drops && (
          <p role="status" className="flex max-w-[65ch] items-start gap-2 text-sm">
            <CircleAlertIcon aria-hidden className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
            Salvar desfaz as conexões de todas as pessoas: o acesso delas é do servidor de antes.
          </p>
        )}
        {outdated && <NewerVersion onLoad={onCancel} />}
        <div className="flex gap-2">
          <Button type="submit" size="sm" className="pointer-coarse:h-11" disabled={save.isPending || outdated}>
            {save.isPending && <Spinner data-icon="inline-start" />}
            {server ? "Salvar" : "Cadastrar servidor"}
          </Button>
          <Button type="button" size="sm" variant="ghost" className="pointer-coarse:h-11" onClick={onCancel}>
            Cancelar
          </Button>
        </div>
      </FieldGroup>
    </form>
  )
}
