import { expect, it } from "vitest"

import { placeActions, stepOf, type HeaderAction } from "./header-space"

const ALL: HeaderAction[] = [
  "shortcuts",
  "editor",
  "record",
  "share",
  "merge-request",
  "attach",
  "overview",
  "changes",
  "alerts",
]

it.each([
  [0, ["alerts", "changes", "overview", "attach", "merge-request", "share", "record", "editor", "shortcuts"]],
  [360, ["changes", "overview", "attach", "merge-request", "share", "record", "editor", "shortcuts"]],
  [500, ["attach", "merge-request", "share", "record", "editor", "shortcuts"]],
  [560, ["merge-request", "share", "record", "editor", "shortcuts"]],
  // Uma ação só ocupa o mesmo espaço que o botão do menu.
  [740, ["editor", "shortcuts"]],
  [800, []],
  [960, []],
])("com %i px, manda ao menu primeiro o menos usado", (width, menu) => {
  expect(placeActions(width, ALL)).toEqual(menu)
})

it("só conta as ações disponíveis", () => {
  expect(placeActions(500, ["alerts", "overview", "shortcuts"])).toEqual([])
})

it("a largura vira o maior degrau que cabe", () => {
  expect([320, 375, 512, 5000].map(stepOf)).toEqual([0, 360, 500, 960])
})
