// Roda num mundo isolado: a página não vê nem troca estas funções.
(action, target, text) => {
  const refs = (globalThis.refs ??= { next: 1, byRef: new Map(), byElement: new WeakMap() })
  const clean = (s, max) => (s ?? "").replace(/\s+/g, " ").trim().slice(0, max)
  const visible = (el) => {
    const box = el.getBoundingClientRect()
    const style = getComputedStyle(el)
    return box.width > 0 && box.height > 0 && style.visibility !== "hidden" && style.opacity !== "0"
  }
  const find = () => {
    if (!target) return { el: document.body }
    if (/^e\d+$/.test(target)) {
      const el = refs.byRef.get(target)?.deref()
      return el?.isConnected ? { el } : { error: `o elemento ${target} não existe mais: leia a página de novo` }
    }
    try {
      const all = [...document.querySelectorAll(target)]
      const el = all.find(visible) ?? all[0]
      return el ? { el } : { error: `nenhum elemento com o seletor ${target}` }
    } catch {
      return { error: `seletor CSS inválido: ${target}` }
    }
  }
  const label = (el) =>
    clean(
      el.getAttribute("aria-label") ||
        (el.getAttribute("aria-labelledby") ?? "").split(/\s+/).map((id) => (id && document.getElementById(id)?.textContent) || "").join(" ").trim() ||
        [...(el.labels ?? [])].map((l) => l.textContent).join(" ") ||
        (el.matches("input[type=submit],input[type=button],input[type=reset]") ? el.value : "") ||
        (el.matches("input,select,textarea") ? "" : el.innerText) ||
        el.getAttribute("placeholder") || el.getAttribute("title") || el.getAttribute("alt") || el.querySelector("img[alt]")?.alt || el.getAttribute("name"),
      120,
    )
  const role = (el) => {
    const tag = el.tagName.toLowerCase()
    if (el.getAttribute("role")) return clean(el.getAttribute("role"), 30)
    if (tag === "a") return "link"
    if (tag === "input") return ["submit", "button", "reset", "image"].includes(el.type) ? "button" : `input ${el.type}`
    return tag
  }
  const elements = (root) => {
    const query = "a[href],button,input:not([type=hidden]),select,textarea,summary,[role=button],[role=link],[role=tab],[role=menuitem],[role=option],[role=checkbox],[role=radio],[role=switch],[contenteditable=true],[contenteditable='']"
    const found = []
    const walk = (node) => {
      for (const el of node.querySelectorAll("*")) {
        if (el.matches(query) && visible(el)) found.push(el)
        if (el.shadowRoot) walk(el.shadowRoot)
      }
    }
    walk(root)
    return found.slice(0, 150).map((el) => {
      let ref = refs.byElement.get(el)
      if (!ref) {
        ref = `e${refs.next++}`
        refs.byElement.set(el, ref)
        refs.byRef.set(ref, new WeakRef(el))
      }
      const state = []
      if (el.disabled || el.getAttribute("aria-disabled") === "true") state.push("desabilitado")
      if (el.checked || el.getAttribute("aria-checked") === "true") state.push("marcado")
      if (el.getAttribute("aria-selected") === "true") state.push("selecionado")
      if (el.getAttribute("aria-expanded") === "true") state.push("aberto")
      let value = ""
      if (el.matches("select")) value = el.selectedOptions[0]?.text
      else if (el.type === "password") value = el.value ? "(preenchido)" : ""
      else if (el.matches("input:not([type=checkbox],[type=radio],[type=submit],[type=button],[type=reset],[type=file]),textarea")) value = el.value
      return { ref, role: role(el), name: label(el), value: clean(value, 120), state: state.join(", ") }
    })
  }

  if (action === "has") return { ok: !!find().el && !find().error && visible(find().el) }
  if (action === "hasText") return { ok: (document.body?.innerText ?? "").includes(text) }
  const { el, error } = find()
  if (error) return { error }
  if (action === "read") {
    const all = el ? (el.innerText ?? el.textContent ?? "") : ""
    const chars = [...all.slice(0, 2 * Number(text) + 1)]
    return { text: chars.slice(0, Number(text)).join(""), truncated: chars.length > Number(text), elements: el ? elements(el) : [] }
  }
  if (el.disabled) return { error: `o elemento ${target} está desabilitado` }
  el.scrollIntoView({ block: "center", inline: "center", behavior: "instant" })
  if (action === "click") {
    const box = el.getBoundingClientRect()
    if (!visible(el)) return { error: `o elemento ${target} não está visível` }
    const x = Math.min(Math.max(box.x + box.width / 2, 1), innerWidth - 1)
    const y = Math.min(Math.max(box.y + box.height / 2, 1), innerHeight - 1)
    let hit = document.elementFromPoint(x, y)
    while (hit?.shadowRoot?.elementFromPoint(x, y) && hit.shadowRoot.elementFromPoint(x, y) !== hit) hit = hit.shadowRoot.elementFromPoint(x, y)
    const related = (a, b) => { for (let n = a; n; n = n.parentNode ?? n.host) if (n === b) return true; return false }
    if (hit && !related(hit, el) && !related(el, hit) && !(el.labels && [...el.labels].some((l) => related(hit, l))))
      return { error: `outro elemento cobre ${target} (como um aviso ou uma janela): leia a página e feche-o antes` }
    return { x, y }
  }
  // Digitar: prepara o campo; o texto entra pelo teclado, salvo onde não há teclado.
  const changed = () => {
    el.dispatchEvent(new Event("input", { bubbles: true }))
    el.dispatchEvent(new Event("change", { bubbles: true }))
    return { done: true }
  }
  if (el.matches("select")) {
    const option = [...el.options].find((o) => o.value === text || o.text.trim() === text.trim())
    if (!option) return { error: `${target} não tem esta opção: veja as que há com browser_read e este mesmo elemento` }
    el.value = option.value
    return changed()
  }
  if (el.matches("input[type=file]")) return { error: "o navegador não envia arquivos" }
  const writable = el.matches("input,textarea")
  if (!writable && !el.isContentEditable) return { error: `não dá para digitar em ${target}` }
  if (el.readOnly) return { error: `o campo ${target} é só para leitura` }
  el.focus()
  if (writable && (text === "" || el.matches("input[type=date],input[type=time],input[type=datetime-local],input[type=month],input[type=week],input[type=color],input[type=range]"))) {
    el.value = text
    if (el.value !== text) return { error: `o campo ${target} não aceita este valor` }
    return changed()
  }
  if (writable) el.select()
  else getSelection().selectAllChildren(el)
  return {}
}
