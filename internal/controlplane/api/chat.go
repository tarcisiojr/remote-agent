package api

import (
	"errors"
	"io"
	"net/http"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/chat"
)

// maxChatBody é o maior pedido aceito de um serviço de chat.
const maxChatBody = 256 << 10

// ChatRoutes expõe a conversa pelos serviços de chat: os canais, para quem administra, a conta
// de cada pessoa e a entrada das mensagens. Nenhuma aceita token de API: um token vazado
// abriria um caminho que continua valendo depois de ele ser revogado.
type ChatRoutes struct{ Chat *chat.Service }

// Register adiciona as rotas.
func (c *ChatRoutes) Register(mux *http.ServeMux, s *Server) {
	const service = "`service` é `slack` ou `google-chat`."
	s.routes(mux,
		route{
			pattern: "GET /api/v1/chat/channels", summary: "Lista os serviços de chat e como cada um vai", handler: c.channels, action: cp.ManageChat, out: chatChannels{},
			note: "`endpoint` é o endereço a cadastrar no serviço. Nenhum segredo volta.",
		},
		route{
			pattern: "PUT /api/v1/chat/channels/{service}", summary: "Liga, desliga ou configura um serviço de chat", handler: c.configure, action: cp.ManageChat,
			body: chat.Settings{}, needs: []string{"enabled"},
			note: service + " Os segredos são conferidos no serviço antes de guardados: `signingSecret` e `botToken` no Slack, `serviceAccount` no Google Chat. O que faltar fica como estava. Trocar de app desfaz as contas ligadas.",
		},
		route{
			pattern: "DELETE /api/v1/chat/channels/{service}", summary: "Remove um serviço de chat", handler: c.remove, action: cp.ManageChat,
			note: service + " Os segredos são apagados, e as contas ligadas, desfeitas.",
		},
		route{pattern: "POST /api/v1/chat/channels/{service}/test", summary: "Confere os segredos guardados no serviço de chat", handler: c.test, action: cp.ManageChat, note: service},
		route{
			pattern: "GET /api/v1/chat/accounts", summary: "Lista os serviços de chat ligados e a conta da pessoa em cada um", handler: c.accounts, out: chat.AccountList{},
			note: "`content` diz se a organização deixa conversar pelo chat; sem ela, vai só o aviso com o link. Um time ainda pode recusar.",
		},
		route{
			pattern: "POST /api/v1/chat/accounts/{service}/code", summary: "Gera o código que liga a conta de chat da pessoa", handler: c.code, status: http.StatusOK, out: chat.Code{},
			note: service + " A pessoa manda o código ao app, em mensagem direta. Ele vale 10 minutos e uma vez; gerar outro cancela o anterior.",
		},
		route{pattern: "DELETE /api/v1/chat/accounts/{service}", summary: "Desfaz a ligação da conta de chat da pessoa", handler: c.unlink, note: service},
	)
	// Chamado pelo serviço de chat: a assinatura dele autentica o pedido, não uma sessão.
	mux.HandleFunc("POST /api/hooks/chat/{service}", c.receive(s))
}

type chatChannels struct {
	Items []chat.Channel `json:"items"`
}

func (c *ChatRoutes) channels(w http.ResponseWriter, r *http.Request) {
	list, err := c.Chat.Channels(r.Context(), UserFrom(r))
	respond(w, http.StatusOK)(chatChannels{list}, err)
}

func (c *ChatRoutes) configure(w http.ResponseWriter, r *http.Request) {
	var req chat.Settings
	if DecodeJSON(w, r, &req) {
		respondEmpty(w, c.Chat.Configure(r.Context(), UserFrom(r), r.PathValue("service"), req))
	}
}

func (c *ChatRoutes) remove(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, c.Chat.Remove(r.Context(), UserFrom(r), r.PathValue("service")))
}

func (c *ChatRoutes) test(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, c.Chat.Test(r.Context(), UserFrom(r), r.PathValue("service")))
}

func (c *ChatRoutes) accounts(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK)(c.Chat.Accounts(r.Context(), UserFrom(r)))
}

func (c *ChatRoutes) code(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	respond(w, http.StatusOK)(c.Chat.NewCode(r.Context(), UserFrom(r), r.PathValue("service")))
}

func (c *ChatRoutes) unlink(w http.ResponseWriter, r *http.Request) {
	respondEmpty(w, c.Chat.Unlink(r.Context(), UserFrom(r), r.PathValue("service")))
}

// receive recebe um pedido do serviço. Quem não prova ser ele só fica sabendo disso.
func (c *ChatRoutes) receive(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxChatBody))
		if err != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "o pedido é grande demais")
			return
		}
		reply, err := c.Chat.Receive(r.Context(), r.PathValue("service"), r.Header, body)
		switch {
		case errors.Is(err, cp.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "este canal não está ligado")
		case errors.Is(err, chat.ErrSignature):
			writeError(w, http.StatusUnauthorized, "invalid_signature", err.Error())
		case err != nil:
			s.log.ErrorContext(r.Context(), "o pedido do serviço de chat não foi aceito", "canal", r.PathValue("service"), "erro", err)
			writeError(w, http.StatusServiceUnavailable, "unavailable", "tente de novo")
		case reply == nil:
			w.WriteHeader(http.StatusOK)
		default:
			writeJSON(w, http.StatusOK, reply)
		}
	}
}
