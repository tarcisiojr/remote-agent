/** O que a API diz que a pessoa pode fazer; a interface não compara papel nem dono. */
export function allows(resource: { can: string[] }, action: string): boolean {
  return resource.can.includes(action)
}
