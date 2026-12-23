/** O que a API aceita numa lista. */
export const MAX_LISTED_HOSTS = 50

/** O domínio no que foi digitado ou colado, na forma da API; vazio se não há um. Quem confere é o servidor. */
export function typedHost(raw: string): string {
  const host = raw
    .trim()
    .toLowerCase()
    .replace(/^[a-z]+:\/\//, "")
    .replace(/[/?#:].*$/, "")
    .replace(/^\*\./, ".")
    .replace(/\.$/, "")
  return /^\.?([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z0-9-]*[a-z][a-z0-9-]*$/.test(host) ? host : ""
}

const within = (list: string, item: string) =>
  list === item || (list.startsWith(".") && `.${item.replace(/^\./, "")}`.endsWith(list))

/** Diz se algo de `host` está nos destinos: um domínio dentro de um coringa, ou o contrário. */
export function reaches(hosts: string[], host: string): boolean {
  return hosts.some((h) => within(h, host) || within(host, h))
}
