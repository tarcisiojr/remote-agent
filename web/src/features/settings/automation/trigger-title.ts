import { type Trigger } from "@/lib/api"

/** Como o gatilho aparece na lista. */
export function triggerTitle(trigger: Trigger): string {
  return trigger.name || trigger.repoUrl.replace(/^https:\/\//, "")
}
