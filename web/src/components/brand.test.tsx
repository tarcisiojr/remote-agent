import { readFileSync } from "node:fs"
import { resolve } from "node:path"
import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { DEFAULT_PRODUCT_NAME } from "@/lib/product"
import { Brand, BrandMark } from "./brand"

const shape = (root: ParentNode) => [...root.querySelectorAll("path")].map((p) => p.getAttribute("d"))

describe("marca", () => {
  it("sozinha, tem nome acessível", () => {
    render(<BrandMark label="Remote Agents" />)
    expect(screen.getByRole("img", { name: "Remote Agents" })).toBeInTheDocument()
  })

  it("ao lado do nome, é decorativa", () => {
    const { container } = render(<Brand name={DEFAULT_PRODUCT_NAME} />)
    expect(screen.queryByRole("img")).toBeNull()
    expect(container.querySelector("svg")).toHaveAttribute("aria-hidden", "true")
  })

  it("só usa cores do tema", () => {
    const { container } = render(<BrandMark />)
    const [ink, prompt] = container.querySelectorAll("path")
    expect(ink).toHaveClass("stroke-current")
    expect(prompt).toHaveClass("stroke-primary")
    expect(container.innerHTML).not.toMatch(/#[0-9a-f]{3,8}|oklch|rgb/i)
  })

  it("põe em minúsculas o nome padrão, e não o da organização", () => {
    const { rerender } = render(<Brand name={DEFAULT_PRODUCT_NAME} />)
    expect(screen.getByText("Remote Agents")).toHaveClass("lowercase")
    rerender(<Brand name="ACME Agents" />)
    expect(screen.getByText("ACME Agents")).not.toHaveClass("lowercase")
  })

  it.each(["public/favicon.svg", "../docs/assets/logo-light.svg", "../docs/assets/logo-dark.svg"])(
    "%s tem o mesmo desenho",
    (file) => {
      // O Vitest roda a partir de web/ (ver vitest.config.ts).
      const svg = new DOMParser().parseFromString(readFileSync(resolve(process.cwd(), file), "utf8"), "image/svg+xml")
      const { container } = render(<BrandMark />)
      expect(shape(svg)).toEqual(expect.arrayContaining(shape(container)))
    }
  )
})
