import { expect, it } from "vitest"

import { validateRepoUrl } from "./repo-url"

it.each(["", "https://gitlab.com/grupo/projeto.git", "https://git.empresa.com:8443/a/b/c"])("aceita %j", (url) => {
  expect(validateRepoUrl(url)).toBeNull()
})

it.each(["http://gitlab.com/a/b", "https://gitlab.com/a", "https://ana:senha@gitlab.com/a/b", "gitlab"])(
  "recusa %j",
  (url) => {
    expect(validateRepoUrl(url)).toMatch(/URL/)
  }
)
