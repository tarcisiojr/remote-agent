package api

import (
	"context"
	"net/http"
	"strings"

	"remote-agents/internal/controlplane/notify"
)

// ChatSender publica uma mensagem num espaço do Google Chat.
type ChatSender interface {
	Send(ctx context.Context, webhook, text string) error
}

// NotificationRoutes deixa cada pessoa escolher onde recebe os avisos da
// plataforma (hoje, um espaço do Google Chat).
type NotificationRoutes struct {
	Secrets interface {
		notify.Secrets
		SetChatWebhook(ctx context.Context, userID, webhook string) error
		DeleteChatWebhook(ctx context.Context, userID string) error
	}
	Chat ChatSender
}

// Register adiciona as rotas.
func (n *NotificationRoutes) Register(mux *http.ServeMux, s *Server) {
	mux.Handle("GET /api/v1/notifications", s.User(n.get))
	mux.Handle("PUT /api/v1/notifications/google-chat", s.User(n.putChat(s)))
	mux.Handle("DELETE /api/v1/notifications/google-chat", s.User(n.deleteChat(s)))
}

// get diz se a pessoa recebe avisos; o webhook, que é uma credencial, não volta.
func (n *NotificationRoutes) get(w http.ResponseWriter, r *http.Request) {
	webhook, err := n.Secrets.ChatWebhook(r.Context(), UserFrom(r).ID)
	if err != nil {
		writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"googleChat": webhook != ""})
}

// chatWelcome é a mensagem que confirma o espaço ao ligar os avisos.
const chatWelcome = "Os avisos da Remote Agents chegam neste espaço: quando um agente precisar de você, abrir um MR ou PR ou uma tarefa autônoma falhar."

// putChat confere o webhook mandando a mensagem de boas-vindas e só então o guarda.
func (n *NotificationRoutes) putChat(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			URL string `json:"url"`
		}
		if !DecodeJSON(w, r, &body) {
			return
		}
		webhook := strings.TrimSpace(body.URL)
		if err := notify.ValidWebhook(webhook); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "validation_failed", err.Error())
			return
		}
		if err := n.Chat.Send(r.Context(), webhook, chatWelcome); err != nil {
			writeError(w, http.StatusUnprocessableEntity, "google_chat_rejected", err.Error())
			return
		}
		user := UserFrom(r)
		if err := n.Secrets.SetChatWebhook(r.Context(), user.ID, webhook); err != nil {
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, "notifications.google_chat", "", "ligado")
		w.WriteHeader(http.StatusNoContent)
	}
}

func (n *NotificationRoutes) deleteChat(s *Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user := UserFrom(r)
		if err := n.Secrets.DeleteChatWebhook(r.Context(), user.ID); err != nil {
			writeError(w, http.StatusBadGateway, "secrets_unavailable", err.Error())
			return
		}
		s.svc.Audit(r.Context(), user, "notifications.google_chat", "", "desligado")
		w.WriteHeader(http.StatusNoContent)
	}
}
