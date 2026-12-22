import { CopyIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { WEBHOOK_EXAMPLES } from "@/lib/webhook-examples"
import { copyText } from "../copy-row"
import { SettingsGroupBlock } from "../settings-section"

/** Um programa que recebe os avisos, em cada linguagem, pronto para copiar. */
export function WebhookExamples() {
  return (
    <SettingsGroupBlock title="Código para receber">
      <p className="max-w-[65ch] text-sm text-muted-foreground">
        Cada exemplo confere a assinatura e o horário do aviso e não trata o mesmo duas vezes. Rode com o segredo em{" "}
        <code className="font-mono text-xs">WEBHOOK_SECRET</code>.
      </p>
      <Tabs defaultValue={WEBHOOK_EXAMPLES[0].id} className="min-w-0">
        <TabsList aria-label="Linguagem" className="pointer-coarse:h-11!">
          {WEBHOOK_EXAMPLES.map((e) => (
            <TabsTrigger key={e.id} value={e.id} className="px-3">
              {e.label}
            </TabsTrigger>
          ))}
        </TabsList>
        {WEBHOOK_EXAMPLES.map((e) => (
          <TabsContent key={e.id} value={e.id} className="flex min-w-0 flex-col gap-1">
            <div className="flex items-center justify-between gap-2">
              <span className="font-mono text-xs text-muted-foreground">{e.file}</span>
              <Button
                variant="ghost"
                size="sm"
                className="pointer-coarse:h-11"
                onClick={() => void copyText(e.code, e.file)}
              >
                <CopyIcon data-icon="inline-start" />
                Copiar
              </Button>
            </div>
            <pre
              tabIndex={0}
              aria-label={e.file}
              className="max-h-96 overflow-auto rounded-md bg-muted p-3 font-mono text-xs outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
            >
              {e.code}
            </pre>
          </TabsContent>
        ))}
      </Tabs>
    </SettingsGroupBlock>
  )
}
