import { PlusIcon, Trash2Icon } from "lucide-react"

import { OptionSelect } from "@/components/option-select"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import type { SandboxSize } from "@/lib/api"
import { formatMemory } from "@/lib/lifecycle"
import { SettingsGroupBlock } from "./settings-section"

const MAX_SIZES = 10
const CPUS = [1, 2, 3, 4, 6, 8, 12, 16, 24, 32, 48, 64]
const MEMORY = [0.5, 1, 1.5, 2, 3, 4, 6, 8, 12, 16, 24, 32, 48, 64, 96, 128, 192, 256].map((gb) => gb * 1024)

/** Opções de um número, com o atual entre elas. */
const options = (presets: number[], current: number, label: (n: number) => string) =>
  [...new Set([...presets, current])].sort((a, b) => a - b).map((n) => ({ value: String(n), label: label(n) }))

/** Tamanhos que as sandboxes podem ter, na ordem em que as pessoas os veem. */
export function SizeCatalog({ sizes, onChange }: { sizes: SandboxSize[]; onChange: (sizes: SandboxSize[]) => void }) {
  const change = (index: number, to: Partial<SandboxSize>) =>
    onChange(sizes.map((size, i) => (i === index ? { ...size, ...to } : size)))
  return (
    <SettingsGroupBlock
      title="Tamanhos"
      action={
        sizes.length < MAX_SIZES && (
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="pointer-coarse:h-11"
            onClick={() => onChange([...sizes, { name: "", cpus: 2, memoryMb: 4096 }])}
          >
            <PlusIcon data-icon="inline-start" />
            Adicionar tamanho
          </Button>
        )
      }
    >
      <p className="max-w-[65ch] text-sm text-pretty text-muted-foreground">
        {sizes.length === 0
          ? "Nenhum tamanho definido: cada blueprint usa os recursos dele. Com tamanhos aqui, as pessoas escolhem entre eles ao criar e no menu da sandbox."
          : "Quem não escolhe usa o do blueprint, e nenhuma sandbox passa do maior destes. Vale ao criar e ao retomar."}
      </p>
      {sizes.length > 0 && (
        <ul className="flex flex-col divide-y divide-border border-y border-border">
          {sizes.map((size, i) => {
            const which = size.name || `tamanho ${i + 1}`
            return (
              // O nome muda enquanto se digita: a posição é o que identifica a linha.
              <li key={i} className="grid grid-cols-[1fr_1fr_auto] gap-2 py-2 sm:grid-cols-[2fr_1fr_1fr_auto]">
                <Input
                  aria-label={`Nome do tamanho ${i + 1}`}
                  required
                  maxLength={40}
                  placeholder="Médio"
                  autoComplete="off"
                  className="col-span-3 sm:col-span-1 pointer-coarse:h-11"
                  value={size.name}
                  onChange={(e) => change(i, { name: e.target.value })}
                />
                <OptionSelect
                  id={`size-cpus-${i}`}
                  label={`CPUs de ${which}`}
                  options={options(CPUS, size.cpus, (n) => (n === 1 ? "1 CPU" : `${n} CPUs`))}
                  value={String(size.cpus)}
                  onChange={(v) => change(i, { cpus: Number(v) })}
                />
                <OptionSelect
                  id={`size-memory-${i}`}
                  label={`Memória de ${which}`}
                  options={options(MEMORY, size.memoryMb, formatMemory)}
                  value={String(size.memoryMb)}
                  onChange={(v) => change(i, { memoryMb: Number(v) })}
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="pointer-coarse:size-11"
                  aria-label={`Remover ${which}`}
                  title="Remover"
                  onClick={() => onChange(sizes.filter((_, other) => other !== i))}
                >
                  <Trash2Icon />
                </Button>
              </li>
            )
          })}
        </ul>
      )}
    </SettingsGroupBlock>
  )
}
