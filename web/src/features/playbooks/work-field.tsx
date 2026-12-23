import type { ReactNode } from "react"

import { OptionSelect } from "@/components/option-select"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import type { Playbook, PlaybookChoice } from "@/lib/api"
import { fillPlaybook, initialValues, playbooksFor, type Work } from "@/lib/playbooks"
import { levelLabel } from "@/lib/profiles"
import { NewVersion } from "./playbook-diff"
import { PlaybookFields } from "./playbook-fields"
import { usePlaybooks } from "./use-playbooks"

const LOOSE = "loose"

/** O playbook em uso, com o conteúdo da versão escolhida e a mais nova, se houver. */
export function useWork(work: Work, pinned?: { choice: PlaybookChoice; content: Playbook }) {
  const list = usePlaybooks().data
  const latest = list?.find((p) => p.id === work.playbook?.id)
  const same = pinned && pinned.choice.id === work.playbook?.id && pinned.choice.version === work.playbook.version
  return {
    list: list ?? [],
    content: same ? pinned.content : latest?.version === work.playbook?.version ? latest?.playbook : undefined,
    newer: latest && work.playbook && latest.version > work.playbook.version ? latest : undefined,
    /** Saiu do alcance da pessoa, ou foi apagado: o que está em uso continua. */
    gone: !!list && !!work.playbook && !latest,
  }
}

const without = <T,>(all: Record<string, T>, key: string): Record<string, T> =>
  Object.fromEntries(Object.entries(all).filter(([k]) => k !== key))

/** O que o agente faz sozinho: um texto solto ou um playbook preso a uma versão. */
export function WorkField({
  id,
  work,
  onChange,
  pinned,
  teamId,
  lends,
  fromEvent = false,
  onChosen,
  detached,
  children,
}: {
  id: string
  work: Work
  onChange: (work: Work) => void
  /** O que já está gravado. */
  pinned?: { choice: PlaybookChoice; content: Playbook }
  teamId: string
  /** Quem responde pelo que roda: só essa pessoa escolhe o playbook e a versão. */
  lends: boolean
  /** Os campos podem vir do evento. */
  fromEvent?: boolean
  /** Para aproveitar o que o playbook sugere; sem playbook, para desfazer. */
  onChosen?: (playbook?: Playbook) => void
  /** O nome do playbook que a cópia não pôde levar: as instruções trazem o texto dele. */
  detached?: string
  /** O campo das instruções soltas. */
  children: ReactNode
}) {
  const { list, content, newer, gone } = useWork(work, pinned)
  const { playbook } = work
  const usable = playbooksFor(list, teamId)
  const set = (to: Partial<PlaybookChoice>) => playbook && onChange({ ...work, playbook: { ...playbook, ...to } })
  const elsewhere = !!playbook && !usable.some((p) => p.id === playbook.id) && list.some((p) => p.id === playbook.id)
  const loose = (
    <>
      {children}
      {detached && (
        <FieldDescription>
          O playbook {detached} não vale na cópia: foi apagado, mudou de versão ou não está ao seu alcance. As
          instruções trazem o texto dele, pronto e solto. Confira antes de criar.
        </FieldDescription>
      )}
    </>
  )
  if (!playbook && (usable.length === 0 || !lends)) return loose
  const options = [
    { value: LOOSE, label: "Escrever as instruções" },
    ...usable.map((p) => ({ value: p.id, label: p.name, group: levelLabel(p.level) })),
  ]
  if (playbook && !usable.some((p) => p.id === playbook.id)) {
    options.push({ value: playbook.id, label: content?.name ?? "Playbook em uso", group: "Em uso" })
  }
  return (
    <>
      <Field>
        <FieldLabel htmlFor={`${id}-playbook`}>De onde vem o pedido</FieldLabel>
        <OptionSelect
          id={`${id}-playbook`}
          options={lends ? options : options.filter((o) => o.value === LOOSE || o.value === playbook?.id)}
          value={playbook?.id ?? LOOSE}
          onChange={(v) => {
            if (v === playbook?.id) return
            const next = usable.find((p) => p.id === v)
            onChosen?.(next?.playbook)
            onChange({
              ...work,
              playbook: next && { id: next.id, version: next.version, values: initialValues(next.playbook), event: {} },
            })
          }}
        />
        {playbook && (
          <FieldDescription>
            Fica na versão {playbook.version}: mudar ou apagar o playbook não muda o que roda aqui.
            {gone && " O original foi apagado ou não está ao seu alcance."}
          </FieldDescription>
        )}
        {elsewhere && (
          <FieldError>Este playbook é de um time e só vale nele. Escolha outro ou escreva as instruções.</FieldError>
        )}
      </Field>
      {!playbook && loose}
      {playbook && !content && (
        <FieldDescription>O conteúdo desta versão não está disponível. Escolha o playbook de novo.</FieldDescription>
      )}
      {playbook && content && (
        <>
          {newer && (
            <NewVersion
              before={content}
              after={newer.playbook}
              version={newer.version}
              canAccept={lends}
              onAccept={() => {
                const texts = newer.playbook.fields.filter((f) => f.type === "text").map((f) => f.key)
                const event = Object.fromEntries(Object.entries(playbook.event).filter(([key]) => texts.includes(key)))
                const values = initialValues(newer.playbook, playbook.values)
                for (const key of Object.keys(event)) delete values[key]
                set({ version: newer.version, values, event })
                // O botão do aceite sai da tela.
                document.getElementById(`${id}-playbook`)?.focus()
              }}
            />
          )}
          <PlaybookFields
            id={id}
            playbook={content}
            values={playbook.values}
            onValue={(key, value) => set({ values: { ...playbook.values, [key]: value } })}
            event={playbook.event}
            onEvent={
              fromEvent
                ? (key, from) => {
                    const event = without(playbook.event, key)
                    const values = without(playbook.values, key)
                    set(from ? { event: { ...event, [key]: from }, values } : { event })
                  }
                : undefined
            }
          />
          {fromEvent && content.fields.some((f) => f.type === "text") && (
            <FieldDescription>
              O que vem do evento foi escrito por outra pessoa: chega ao agente marcado como dado, e não como instrução.
            </FieldDescription>
          )}
          <div className="flex flex-col gap-2">
            <p className="text-sm font-medium">Pedido que o agente recebe</p>
            <pre
              tabIndex={0}
              aria-label="Pedido que o agente recebe"
              className="max-h-60 w-full overflow-auto rounded-md bg-muted/50 px-3 py-2 font-mono text-xs leading-5 break-words whitespace-pre-wrap outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
            >
              {fillPlaybook(content, playbook.values, playbook.event)}
            </pre>
          </div>
        </>
      )}
    </>
  )
}

/** "Corrigir um defeito, versão 2", com o aviso de que há outra. */
export function usePinnedSummary(choice?: PlaybookChoice | null, content?: Playbook): string {
  const latest = usePlaybooks(!!choice).data?.find((p) => p.id === choice?.id)
  if (!choice || !content) return ""
  const newer = latest && latest.version > choice.version ? " · há versão nova" : ""
  return `Playbook ${content.name}, versão ${choice.version}${newer}`
}
