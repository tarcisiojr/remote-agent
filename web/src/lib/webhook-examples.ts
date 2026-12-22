import go from "../../../examples/webhooks/receptor.go?raw"
import node from "../../../examples/webhooks/receptor.mjs?raw"
import python from "../../../examples/webhooks/receptor.py?raw"
import shell from "../../../examples/webhooks/conferir.sh?raw"

/** Os mesmos arquivos de `examples/webhooks`, que os testes do control plane executam. */
export const WEBHOOK_EXAMPLES = [
  { id: "node", label: "Node", file: "receptor.mjs", code: node },
  { id: "python", label: "Python", file: "receptor.py", code: python },
  { id: "go", label: "Go", file: "receptor.go", code: go },
  { id: "shell", label: "Shell", file: "conferir.sh", code: shell },
]
