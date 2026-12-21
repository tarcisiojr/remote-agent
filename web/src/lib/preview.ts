/**
 * Abre a porta da sandbox numa aba nova.
 *
 * A aba abre antes de pedir o link: no Safari (iPhone e iPad), uma aba aberta
 * depois de um `await` é bloqueada. A aba nasce sem `opener`, para que a página
 * da sandbox, escrita pelo agente, não alcance a plataforma.
 *
 * @example
 * await openPreview(() => api.openPreview("sbx-a5vl", 8090).then((r) => r.url))
 */
export async function openPreview(link: () => Promise<string>, open: typeof window.open = window.open): Promise<void> {
  const tab = open("", "_blank")
  if (tab) {
    tab.opener = null
  }
  try {
    const url = await link()
    if (tab) {
      tab.location.href = url
    } else {
      // Bloqueador de pop-ups: tenta de novo, já com o endereço.
      open(url, "_blank", "noopener")
    }
  } catch (err) {
    tab?.close()
    throw err
  }
}
