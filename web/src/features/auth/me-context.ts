import { createContext } from "react"

import type { Me } from "@/lib/api/types"

/** Quem está usando a plataforma; leia com `useMe`. */
export const MeContext = createContext<Me | null>(null)
