// Avisa num canal de chat quando um agente precisa de alguém. Serve para qualquer
// chat que receba {"text": "..."} num webhook de entrada.
//
//   WEBHOOK_SECRET=whsec_... CHAT_URL=https://chat.example.com/hooks/... node chat.mjs
import { listen } from "./receptor.mjs"

const messages = {
  "session.waiting": ({ sandbox, session }) => [`${session.name ? `A sessão ${session.name}` : "Uma sessão"} de ${name(sandbox)} espera alguém`, session.url],
  "task.waiting": ({ task }) => [`A tarefa em ${task.project} espera alguém`, task.url],
  "task.failed": ({ task }) => [`A tarefa em ${task.project} falhou`, task.url],
  "change.opened": ({ change }) => [`${change.ref} está pronto para revisão`, change.url],
}

// O título e o nome da sessão só vêm no webhook de "Meus recursos".
const name = (sandbox) => sandbox.title ?? sandbox.id

listen(async (event) => {
  const message = messages[event.type]
  if (!message) return // os outros eventos não interessam ao canal
  const [text, url] = message(event.data)
  // O título e a sessão são escritos fora do chat: sem isto, um "<!channel>"
  // neles chamaria todo mundo.
  const safe = `${text} (${event.data.owner.name})`.replace(/[<>&@]/g, "")
  const res = await fetch(process.env.CHAT_URL, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ text: url ? `${safe}\n${url}` : safe }),
    signal: AbortSignal.timeout(5000), // a plataforma espera 10 segundos
  })
  if (!res.ok) throw new Error(`o chat respondeu ${res.status}`)
  console.log("avisado", event.id)
})
