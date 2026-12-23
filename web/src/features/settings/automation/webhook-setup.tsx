import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { WebhookIcon } from "lucide-react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Skeleton } from "@/components/ui/skeleton"
import { api, type Trigger } from "@/lib/api"
import { authHeader, curlExample, DATADOG_PAYLOAD, isTool, sourceName, type ToolSource } from "@/lib/trigger-source"
import { CopyRow } from "../copy-row"
import { LoadError } from "../load-error"
import { triggerTitle } from "./trigger-title"
import { queryKeys } from "@/lib/query-keys"

export function WebhookInstructions({ trigger, onDone }: { trigger: Trigger; onDone: () => void }) {
  return (
    <Alert className="max-w-xl">
      <WebhookIcon />
      <AlertTitle>
        {trigger.provider === "custom"
          ? "Configure o webhook na ferramenta"
          : `Configure o webhook no ${sourceName(trigger.provider)}`}
      </AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col gap-3">
        <WebhookSteps trigger={trigger} />
        <Button size="sm" variant="outline" className="self-start pointer-coarse:h-11" onClick={onDone}>
          Já configurei
        </Button>
      </AlertDescription>
    </Alert>
  )
}

/** Onde colar a URL e o segredo no servidor do repositório. */
function WebhookSteps({ trigger }: { trigger: Trigger }) {
  if (isTool(trigger.provider)) {
    return <ToolSteps tool={trigger.provider} url={trigger.webhookUrl} secret={trigger.secret ?? ""} />
  }
  const github = trigger.provider === "github"
  const secretLabel = github ? "Secret" : "Token secreto"
  return (
    <>
      {github ? (
        <p>
          No repositório, abra Settings → Webhooks → Add webhook, cole a URL e o secret. Em eventos individuais, marque{" "}
          <strong className="font-medium">Issues</strong>, <strong className="font-medium">Issue comments</strong>,{" "}
          <strong className="font-medium">Pull requests</strong> e{" "}
          <strong className="font-medium">Pull request review comments</strong>. Se ele corrigir o CI, marque também{" "}
          <strong className="font-medium">Workflow runs</strong>.
        </p>
      ) : (
        <p>
          No projeto, abra Configurações → Webhooks, cole a URL e o token secreto e marque os eventos{" "}
          <strong className="font-medium">Issues</strong>, <strong className="font-medium">Comentários</strong> e{" "}
          <strong className="font-medium">Merge requests</strong>. Se ele corrigir o CI, marque também{" "}
          <strong className="font-medium">Eventos de pipeline</strong>.
        </p>
      )}
      <CopyRow label="URL" value={trigger.webhookUrl} />
      <CopyRow label={secretLabel} value={trigger.secret ?? ""} />
      <p className="text-muted-foreground">Chamadas sem esse {github ? "secret" : "token"} são recusadas.</p>
    </>
  )
}

/** O mesmo para o Grafana, o Datadog e as demais ferramentas. */
function ToolSteps({ tool, url, secret }: { tool: ToolSource; url: string; secret: string }) {
  return (
    <>
      {tool === "grafana" && (
        <p>
          Em Alerting → Contact points, crie um contato do tipo <strong className="font-medium">Webhook</strong> com a
          URL. Nas opções, deixe o Authorization Header Scheme como <strong className="font-medium">Bearer</strong> e
          cole o token em Credentials. Depois, use o contato numa política de notificação.
        </p>
      )}
      {tool === "datadog" && (
        <p>
          Em Integrations → Webhooks, crie um webhook com a URL, o payload e os custom headers abaixo. Nos monitores que
          devem acionar o agente, mencione <code className="font-mono">@webhook-nome</code> na mensagem.
        </p>
      )}
      {tool === "custom" && (
        <p>
          Envie um POST para a URL com o token no cabeçalho <code className="font-mono">Authorization: Bearer</code>. O
          corpo pode ser qualquer JSON ou texto; os campos <code className="font-mono">title</code>,{" "}
          <code className="font-mono">url</code> e <code className="font-mono">id</code> são aproveitados. Repetir o
          mesmo id em 24 horas não abre outra tarefa.
        </p>
      )}
      <CopyRow label="URL" value={url} />
      {tool === "datadog" ? (
        <>
          <CopyRow label="Payload" value={DATADOG_PAYLOAD} />
          <CopyRow label="Custom headers" value={authHeader(secret)} />
        </>
      ) : (
        <CopyRow label="Token" value={secret} />
      )}
      {tool === "custom" && <CopyRow label="Teste (curl)" value={curlExample(url, secret)} />}
      <p className="text-muted-foreground">
        Chamadas sem esse token são recusadas. O administrador limita quantas tarefas cada gatilho abre por hora.
      </p>
    </>
  )
}

/** Mostra de novo a URL e o segredo; o segredo só sai do servidor ao abrir. */
export function WebhookPopover({ trigger }: { trigger: Trigger }) {
  const [open, setOpen] = useState(false)
  const webhook = useQuery({
    queryKey: queryKeys.triggerWebhook(trigger.id),
    queryFn: () => api.getTriggerWebhook(trigger.id),
    enabled: open,
    gcTime: 0,
    retry: false,
  })
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="sm"
            className="pointer-coarse:h-11"
            aria-label={`Configurar o webhook de ${triggerTitle(trigger)}`}
          >
            <WebhookIcon data-icon="inline-start" />
            URL e {trigger.provider === "github" ? "secret" : "token"}
          </Button>
        }
      />
      <PopoverContent
        aria-label="Configurar o webhook"
        align="end"
        className="flex w-[28rem] max-w-[calc(100vw-1rem)] flex-col gap-3"
      >
        {webhook.isPending && <Skeleton className="h-32 w-full" />}
        {webhook.isError && <LoadError what="o webhook" error={webhook.error} onRetry={() => void webhook.refetch()} />}
        {webhook.data && <WebhookSteps trigger={webhook.data} />}
      </PopoverContent>
    </Popover>
  )
}
