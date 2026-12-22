import { ChevronRightIcon } from "lucide-react"

import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"

const FIXED: [what: string, why: string][] = [
  ["O token de código não entra na sandbox", "O agente lê tudo o que há nela, e poderia levá-lo para fora."],
  ["O push só vai ao repositório da sandbox", "A conta da pessoa alcança muitos outros."],
  ["A plataforma não aceita MRs, nem oferece isso ao agente", "A revisão de uma pessoa fica entre ele e a produção."],
  ["O texto do agente não vira ação rápida do GitLab", "Um /approve escrito por ele valeria como o da pessoa."],
  ["Com a conta do time, as opções do git push são recusadas", "O MR sairia sem dizer quem o pediu."],
  [
    "Só o dono abre o terminal, e só ele convida",
    "Ali estão o login e os segredos dele, inclusive para quem administra.",
  ],
  [
    "A sandbox só sai para a rede pelo proxy",
    "É o que contém vazamentos. A lista de destinos se ajusta; o caminho, não.",
  ],
  ["Docker só dentro da microVM", "Num container comum, ele daria acesso à máquina."],
  ["O agente não entrega um blueprint a outras pessoas sem aprovação", "Ele roda scripts com a conta de quem o usa."],
  [
    "A sandbox usa exatamente a imagem que foi construída",
    "Trocar a imagem no registro ou no banco faz a sandbox nova ser recusada.",
  ],
  ["Mudanças de segurança vão para a auditoria", "Uma regra que apagasse o próprio rastro não serviria."],
]

/** O que nenhum nível desliga, com o porquê. */
export function FixedProtections() {
  return (
    <Collapsible>
      <CollapsibleTrigger className="group flex w-full items-center gap-2 rounded-md py-2 text-left outline-none hover:bg-muted/50 focus-visible:ring-3 focus-visible:ring-ring/50 pointer-coarse:min-h-11">
        <ChevronRightIcon
          aria-hidden
          className="size-4 shrink-0 text-muted-foreground transition-transform group-data-panel-open:rotate-90 motion-reduce:transition-none"
        />
        <span className="text-sm font-semibold">O que não se desliga</span>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <dl className="flex max-w-[65ch] flex-col gap-3 pt-2 pl-6 text-sm">
          {FIXED.map(([what, why]) => (
            <div key={what}>
              <dt className="font-medium">{what}</dt>
              <dd className="text-muted-foreground">{why}</dd>
            </div>
          ))}
        </dl>
      </CollapsibleContent>
    </Collapsible>
  )
}
