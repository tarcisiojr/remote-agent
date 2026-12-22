// Receptor de webhooks da plataforma, só com o Node (20 ou mais novo).
//
//   WEBHOOK_SECRET=whsec_... node receptor.mjs
import { createHmac, timingSafeEqual } from "node:crypto"
import { createServer } from "node:http"
import { pathToFileURL } from "node:url"

// Confere o horário e a assinatura. body é o Buffer exato que chegou: ler o JSON
// e escrevê-lo de novo muda os bytes, e a assinatura não bate mais.
export function verify(secret, headers, body) {
  const id = headers["webhook-id"]
  const timestamp = headers["webhook-timestamp"]
  if (!(Math.abs(Date.now() / 1000 - Number(timestamp)) <= 300)) throw new Error("horário fora da janela de 5 minutos")
  const key = Buffer.from(secret.replace(/^whsec_/, ""), "base64")
  if (key.length === 0) throw new Error("WEBHOOK_SECRET inválido")
  const want = Buffer.from("v1," + createHmac("sha256", key).update(`${id}.${timestamp}.`).update(body).digest("base64"))
  // Durante a troca do segredo vêm duas assinaturas: basta uma bater.
  const matches = String(headers["webhook-signature"]).split(" ").some((signature) => {
    const got = Buffer.from(signature)
    return got.length === want.length && timingSafeEqual(got, want)
  })
  if (!matches) throw new Error("assinatura inválida")
}

// Sobe o receptor. handle recebe cada evento uma vez; se ele falhar, a
// plataforma envia de novo mais tarde.
export function listen(handle) {
  const secret = process.env.WEBHOOK_SECRET ?? ""
  // Os eventos já tratados: a mesma entrega pode chegar mais de uma vez. Com mais
  // de uma cópia deste programa, guarde-os num banco.
  const seen = new Set()
  const [host, port] = (process.env.ADDR ?? "127.0.0.1:8000").split(":")
  createServer(async (req, res) => {
    let event
    try {
      const chunks = []
      let size = 0
      for await (const chunk of req) {
        if ((size += chunk.length) > 1 << 20) throw new Error("corpo grande demais")
        chunks.push(chunk)
      }
      const body = Buffer.concat(chunks)
      verify(secret, req.headers, body)
      event = JSON.parse(body)
    } catch (err) {
      return res.writeHead(401).end(err.message)
    }
    if (!seen.has(event.id)) {
      seen.add(event.id)
      try {
        await handle(event)
      } catch (err) {
        console.error("falhou", event.id, err.message)
        seen.delete(event.id)
        return res.writeHead(500).end("tente de novo")
      }
    }
    res.writeHead(204).end()
  }).listen(Number(port), host, () => console.log("ouvindo em", `${host}:${port}`))
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  // O seu código entra aqui.
  listen(async (event) => console.log("recebido", event.id, event.type))
}
