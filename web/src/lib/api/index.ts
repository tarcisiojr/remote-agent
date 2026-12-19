import { createDemoApi } from "./demo-api"
import { createHttpApi } from "./http-api"
import type { PlatformApi } from "./types"

/** Indica se a interface roda com dados de demonstração (VITE_DEMO=true). */
export const isDemo = import.meta.env.VITE_DEMO === "true"

/** API usada pela interface: Relay real ou demonstração. */
export const api: PlatformApi = isDemo ? createDemoApi() : createHttpApi()

export * from "./types"
export { MAX_UPLOAD_BYTES } from "./http-api"
