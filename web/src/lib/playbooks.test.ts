import { describe, expect, it } from "vitest"

import type { Playbook, PlaybookField, UsablePlaybook } from "./api"
import {
  badKeys,
  citedKeys,
  diffLines,
  fieldsOf,
  fillPlaybook,
  incomplete,
  initialValues,
  missingFields,
  playbooksFor,
  playbookText,
  usesLabel,
  workOf,
  workRequest,
} from "./playbooks"

const field = (key: string, p: Partial<PlaybookField> = {}): PlaybookField => ({
  key,
  label: key.toUpperCase(),
  type: "text",
  required: true,
  ...p,
})
const playbook = (text: string, ...fields: PlaybookField[]): Playbook => ({ name: "P", description: "", text, fields })

describe("campos do texto", () => {
  it("lê cada campo uma vez, na ordem, e aponta os nomes que o servidor recusa", () => {
    const text = "{{b}} e {{ a }} e {{b}}, {{Não vale}} e {{}}"
    expect(citedKeys(text)).toEqual(["b", "a", "Não vale", ""])
    expect(badKeys(text)).toEqual(["Não vale", ""])
  })

  it("guarda o que já se sabia de um campo e começa o novo como texto obrigatório", () => {
    const known = [field("a", { label: "Alvo" }), field("sumiu")]
    expect(fieldsOf("{{novo}} {{a}} {{Ruim}}", known)).toEqual([
      { key: "novo", label: "", type: "text", required: true, initial: "" },
      known[0],
    ])
  })
})

describe("preencher", () => {
  const choice = field("tipo", { type: "choice", options: ["x", "y"], initial: "x" })

  it("começa com os valores iniciais e só aproveita os que o campo ainda aceita", () => {
    const p = playbook("", field("a", { initial: "um" }), choice, field("b"))
    expect(initialValues(p)).toEqual({ a: "um", tipo: "x", b: "" })
    expect(initialValues(p, { a: "", tipo: "z", b: "dois", fora: "?" })).toEqual({ a: "", tipo: "x", b: "dois" })
  })

  it("diz o que falta, menos o que vem do evento", () => {
    const p = playbook("", field("a"), field("b", { required: false }), field("c"))
    expect(missingFields(p, { a: " " }, { c: "body" }).map((f) => f.key)).toEqual(["a"])
  })

  it("não interpreta o que foi preenchido e marca o que vem do evento", () => {
    const p = playbook("{{ a }} · {{b}} · {{c}}", field("a"), field("b"), field("c"))
    expect(fillPlaybook(p, { a: " $& {{b}} ", b: "dois" }, { c: "title" })).toBe(
      "$& {{b}} · dois · [C: título do evento]"
    )
  })
})

it("mostra o playbook inteiro em texto", () => {
  const p = playbook(
    "Faça {{a}}",
    field("a", { initial: "já" }),
    field("b", { type: "choice", options: ["x", "y"], required: false })
  )
  expect(playbookText(p)).toBe(
    'Faça {{a}}\n\nCampos:\n- {{a}} A: texto; obrigatório; começa com "já"\n- {{b}} B: escolha entre x, y; opcional'
  )
  expect(playbookText(playbook("Só isto"))).toBe("Só isto")
})

it("compara linha a linha", () => {
  expect(diffLines("a\nb\nc", "a\nx\nc\nd")).toEqual([
    { mark: " ", text: "a" },
    { mark: "-", text: "b" },
    { mark: "+", text: "x" },
    { mark: " ", text: "c" },
    { mark: "+", text: "d" },
  ])
})

it("deixa de fora os playbooks de outro time", () => {
  const list = [
    { id: "1", level: "person" },
    { id: "2", level: "team", teamId: "web" },
    { id: "3", level: "organization" },
  ] as UsablePlaybook[]
  expect(playbooksFor(list, "").map((p) => p.id)).toEqual(["1", "3"])
  expect(playbooksFor(list, "web").map((p) => p.id)).toEqual(["1", "2", "3"])
})

it("conta os usos em palavras", () => {
  expect([undefined, 1, 1200].map((uses) => usesLabel({ uses }))).toEqual([
    "ainda não usado",
    "usado 1 vez",
    "usado 1.200 vezes",
  ])
})

it("envia o playbook ou as instruções, nunca os dois", () => {
  const choice = { id: "p", version: 2, values: { a: "um" }, event: {} }
  expect(workOf({ instructions: "solta", playbook: null })).toEqual({ instructions: "solta" })
  // Voltar às instruções soltas começa do zero: o texto era do playbook.
  const work = workOf({ instructions: "saiu do playbook", playbook: { ...choice, content: playbook("") } as never })
  expect(work).toEqual({ instructions: "", playbook: choice })
  expect(workRequest(work)).toEqual({ playbook: choice })
  expect(workRequest({ instructions: "solta" })).toEqual({ instructions: "solta" })
  const content = playbook("{{a}}", field("a"))
  expect(incomplete(work, content, true)).toBe(false)
  expect(incomplete({ ...work, playbook: { ...choice, values: {} } }, content, false)).toBe(true)
  // Sem o conteúdo à mão, quem confere é o servidor.
  expect(incomplete({ ...work, playbook: { ...choice, values: {} } }, undefined, true)).toBe(false)
  expect(incomplete({ instructions: " " }, undefined, true)).toBe(true)
  expect(incomplete({ instructions: " " }, undefined, false)).toBe(false)
})
