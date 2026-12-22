import { expect, it } from "vitest"

import { commandersOf } from "./commanders"

it.each([
  ["uma conta pessoal", ["ana"], [], ["ana"], []],
  ["duas contas pessoais", ["ana", "ana-lima"], [], ["ana", "ana-lima"], []],
  ["nenhuma", [], [], [], []],
  ["um liberado, sem repetir", ["ana"], ["Ana", "caio"], ["ana", "caio"], []],
  ["o robô liberado por engano", ["ana"], ["Acme-Bot"], ["ana"], ["Acme-Bot"]],
  ["o robô conectado como pessoal", ["acme-bot"], [], [], []],
])("quem comanda: %s", (_name, personal, allowed, users, ignored) => {
  expect(commandersOf(personal, ["acme-bot"], allowed)).toEqual({ users, ignored })
})
