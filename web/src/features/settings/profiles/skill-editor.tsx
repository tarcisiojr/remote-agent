import { useEffect, useRef, useState } from "react"
import { useMutation } from "@tanstack/react-query"
import { ArrowLeftIcon, PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Field, FieldError, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { api, type ProfileItem, type ProfilePolicy } from "@/lib/api"
import { filePathError, SKILL_FILE, skillName, sortedFiles } from "@/lib/profiles"
import { toastError } from "@/lib/toast-error"
import { ConfirmDeleteButton } from "../confirm-delete-button"
import { onEscape } from "../duplicate/use-duplicate"
import { FilePicker } from "./file-viewer"
import { NewerVersion } from "./newer-version"
import { useRefreshProfiles } from "./use-refresh-profiles"

/** O que se abre no editor: uma skill nova, uma importada ou a que já existe. */
export interface SkillDraft {
  files: Record<string, string>
  item?: ProfileItem
  imported?: boolean
  /** O nome da skill de que esta é a cópia. */
  copyOf?: string
}

interface SkillEditorProps {
  level: string
  draft: SkillDraft
  skills: ProfileItem[]
  policy: ProfilePolicy
  onClose: () => void
}

/** Edição dos arquivos de uma skill. Nada é gravado antes de salvar, nem o que veio de um arquivo. */
export function SkillEditor({ level, draft, skills, policy, onClose }: SkillEditorProps) {
  const refresh = useRefreshProfiles()
  // O botão que abriu o editor saiu da tela: quem usa teclado ou leitor de tela segue daqui.
  const heading = useRef<HTMLHeadingElement>(null)
  const back = useRef<HTMLDivElement>(null)
  const editor = useRef<HTMLTextAreaElement>(null)
  useEffect(() => {
    if (!draft.copyOf) {
      heading.current?.focus()
      return
    }
    // Na cópia, o que falta é o nome, que fica no cabeçalho do SKILL.md.
    const name = skillName(draft.files)
    const at = draft.files[SKILL_FILE].indexOf(name)
    editor.current?.focus()
    editor.current?.setSelectionRange(at, at + name.length)
  }, [draft])
  const [files, setFiles] = useState(draft.files)
  const [selected, setSelected] = useState(SKILL_FILE)
  const paths = sortedFiles(files)
  // Importar uma skill que já existe no perfil grava uma versão nova dela.
  const [known] = useState(skills)
  const target = draft.item ?? known.find((s) => s.name === skillName(files))
  const newest = skills.find((s) => s.id === target?.id)
  const outdated = newest !== undefined && newest.version !== target?.version
  const dirty = draft.imported || JSON.stringify(files) !== JSON.stringify(draft.files)
  const save = useMutation({
    mutationFn: () => (target ? api.updateSkill(target.id, files, target.version) : api.createSkill(level, files)),
    onSuccess: async (saved) => {
      await refresh()
      toast.success(`Skill ${saved.name} salva`, {
        description: "Vale para as sandboxes que ligarem a partir de agora.",
      })
      onClose()
    },
    onError: async (err) => {
      toastError("Não foi possível salvar a skill")(err)
      await refresh()
    },
  })
  const title = draft.item
    ? `Editar ${draft.item.name}`
    : draft.imported
      ? "Conferir a skill importada"
      : draft.copyOf
        ? `Duplicar ${draft.copyOf}`
        : "Nova skill"
  return (
    <section
      className="flex max-w-4xl flex-col gap-5 px-6 py-5 lg:px-8"
      // Pelo botão de voltar, que pergunta antes de descartar o que a pessoa escreveu.
      onKeyDown={(e) => {
        if (draft.copyOf) onEscape(() => back.current?.querySelector("button")?.click())(e)
      }}
    >
      <div ref={back} className="flex flex-col gap-3">
        {dirty ? (
          <ConfirmDeleteButton
            label="Voltar para Perfis e skills"
            title="Descartar o que você escreveu?"
            description="A skill não foi salva."
            confirmLabel="Descartar"
            icon={<ArrowLeftIcon data-icon="inline-start" />}
            text="Perfis e skills"
            className="-ml-2 self-start"
            onConfirm={onClose}
          />
        ) : (
          <Button variant="ghost" size="sm" className="-ml-2 self-start pointer-coarse:h-11" onClick={onClose}>
            <ArrowLeftIcon data-icon="inline-start" />
            Perfis e skills
          </Button>
        )}
        <div className="flex max-w-[65ch] flex-col gap-1">
          <h2 ref={heading} tabIndex={-1} className="text-base font-semibold break-words outline-none">
            {title}
          </h2>
          <p className="text-sm text-muted-foreground">
            {draft.imported
              ? "Nada foi salvo ainda. Leia todos os arquivos: o agente vai seguir o que está neles."
              : draft.copyOf
                ? "Nada foi salvo ainda. O nome da cópia fica no cabeçalho do SKILL.md: com o nome da original, salvar gravaria uma versão nova dela."
                : "O agente vê o nome e a descrição em toda sessão, e abre o resto quando a tarefa combina com a descrição. Diga nela quando usar."}
          </p>
          {!draft.item && target && (
            <p role="status" className="text-sm">
              Já existe a skill <span className="font-mono">{target.name}</span> neste perfil. Salvar cria a versão{" "}
              {target.version + 1} dela.
            </p>
          )}
        </div>
      </div>
      <form
        aria-label={title}
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault()
          if (!outdated) save.mutate()
        }}
      >
        <div className="flex flex-col gap-2">
          <FilePicker paths={paths} selected={selected} onSelect={setSelected} />
          <Textarea
            ref={editor}
            aria-label={`Conteúdo de ${selected}`}
            spellCheck={false}
            autoCapitalize="off"
            autoCorrect="off"
            className="max-h-[60vh] min-h-72 font-mono leading-5"
            value={files[selected]}
            onChange={(e) => setFiles({ ...files, [selected]: e.target.value })}
          />
          {selected !== SKILL_FILE && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="-ml-2.5 self-start pointer-coarse:h-11"
              onClick={() => {
                setFiles(Object.fromEntries(Object.entries(files).filter(([p]) => p !== selected)))
                setSelected(SKILL_FILE)
              }}
            >
              Tirar este arquivo
            </Button>
          )}
        </div>
        <NewFile
          paths={paths}
          onAdd={(path) => {
            setFiles({ ...files, [path]: "" })
            setSelected(path)
          }}
        />
        <p className="max-w-[65ch] text-xs text-muted-foreground">
          Só texto, até {policy.maxFiles} arquivos de {policy.maxFileKb} KB.{" "}
          {policy.commands
            ? "Scripts são aceitos e rodam com as contas e variáveis de quem usa a skill."
            : "Scripts e comandos que rodam sozinhos não são aceitos pelas regras da organização ou do time."}{" "}
          Não escreva senhas nem tokens.
        </p>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="submit"
            size="sm"
            className="pointer-coarse:h-11"
            disabled={save.isPending || outdated || (!!draft.item && !dirty)}
          >
            {save.isPending && <Spinner data-icon="inline-start" />}
            Salvar skill
          </Button>
          {outdated && <NewerVersion onLoad={onClose} />}
        </div>
      </form>
    </section>
  )
}

function NewFile({ paths, onAdd }: { paths: string[]; onAdd: (path: string) => void }) {
  const [path, setPath] = useState("")
  const error = filePathError(path.trim(), paths)
  const add = () => {
    if (!path.trim() || error) return
    onAdd(path.trim())
    setPath("")
  }
  return (
    <Field data-invalid={error ? true : undefined} className="max-w-md">
      <FieldLabel htmlFor="skill-file">Outro arquivo (opcional)</FieldLabel>
      <div className="flex gap-2">
        <Input
          id="skill-file"
          autoComplete="off"
          placeholder="referencias/api.md"
          className="font-mono pointer-coarse:h-11"
          aria-invalid={error ? true : undefined}
          value={path}
          onChange={(e) => setPath(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter") return
            // Enter aqui inclui o arquivo, em vez de salvar a skill.
            e.preventDefault()
            add()
          }}
        />
        <Button
          type="button"
          variant="outline"
          className="pointer-coarse:h-11"
          disabled={!path.trim() || !!error}
          onClick={add}
        >
          <PlusIcon data-icon="inline-start" />
          Incluir
        </Button>
      </div>
      {error && <FieldError>{error}</FieldError>}
    </Field>
  )
}
