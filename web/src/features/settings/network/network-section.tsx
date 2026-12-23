import { useState } from "react"

import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { SettingsGroupBlock, SettingsSection } from "../settings-section"
import { NetworkBlocks } from "./network-blocks"
import { NetworkGrants } from "./network-grants"
import { NetworkHosts } from "./network-hosts"
import { NetworkIdentityAlert } from "./network-identity"
import { NetworkRequests } from "./network-requests"
import { useAllowHost } from "./use-network"

/** Destinos da internet que as sandboxes alcançam pelo proxy de saída. */
export function NetworkSection() {
  return (
    <SettingsSection
      id="network"
      title="Rede"
      description="Destinos da internet que as sandboxes podem acessar. O proxy de saída recusa todo o resto. Mudanças valem para todas as sandboxes em até 15 segundos."
    >
      <NetworkIdentityAlert />
      <NetworkRequests />
      <AllowHostForm />
      <NetworkBlocks />
      <NetworkHosts />
      <NetworkGrants />
    </SettingsSection>
  )
}

function AllowHostForm() {
  const [host, setHost] = useState("")
  const allow = useAllowHost(() => setHost(""))
  return (
    <SettingsGroupBlock title="Liberar destino">
      <form
        className="max-w-xl"
        onSubmit={(e) => {
          e.preventDefault()
          if (host.trim()) allow.mutate(host)
        }}
      >
        <Field>
          <FieldLabel htmlFor="network-host" className="sr-only">
            Domínio ou URL
          </FieldLabel>
          <div className="flex gap-2">
            <Input
              id="network-host"
              className="font-mono"
              placeholder="pypi.org ou *.empresa.com"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              value={host}
              onChange={(e) => setHost(e.target.value)}
            />
            <Button type="submit" className="pointer-coarse:h-11" disabled={!host.trim() || allow.isPending}>
              Liberar
            </Button>
          </div>
          <FieldDescription>
            Cole uma URL ou um domínio; <span className="font-mono">*.dominio</span> vale para os subdomínios. Qualquer
            destino liberado pode receber dados das sandboxes: prefira os que só servem downloads.
          </FieldDescription>
        </Field>
      </form>
    </SettingsGroupBlock>
  )
}
