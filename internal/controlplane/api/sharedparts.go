package api

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"remote-agents/internal/controlplane/sharing"
	"remote-agents/internal/protocol"
)

const (
	// downloadChunk é quanto vai por vez a quem baixa um anexo, e downloadWrite, quanto
	// se espera por um navegador que não lê.
	downloadChunk = 32 << 10
	downloadWrite = 30 * time.Second
)

// partRoutes expõem o que o dono abre num convite além da tela. As mudanças e os anexos são só
// leitura, e nenhuma rota do dono passa a aceitar outra pessoa.
func (s *Server) partRoutes(mux *http.ServeMux) {
	s.routes(mux,
		route{
			pattern: "PUT /api/v1/sandboxes/{id}/sessions/{name}/shares/access", summary: "Escolhe o que um convite mostra além da tela", handler: s.handleShareAccess,
			note: "Informe `shareId` ou `teamId`, que vale para quem foi convidado por aquele time. `changes` mostra as mudanças da sandbox inteira, também as de outras sessões e o que ainda não foi commitado, `attachments`, os anexos desta, e `previewPort`, a aplicação de uma porta aberta na sandbox, que a pessoa usa como você usaria; zero fecha. Envie só o que muda: o que não vier fica como está. Desligar derruba na hora quem estava usando, e vale mesmo que o resto do pedido seja recusado. A política pode não deixar oferecer, e uma sandbox antiga não mostra anexos.",
			body: sharing.AccessRequest{},
		},
		route{
			pattern: "GET /api/v1/shared-sessions/{id}/changes", summary: "Mostra as mudanças da sandbox a quem acompanha", handler: s.handleSharedChanges,
			note:  "Só se o dono deixou. Os commits e os arquivos ou, com `path`, o diff de um arquivo. O diário dos agentes não vem.",
			query: []param{{name: "path", about: "Arquivo de que se quer o diff"}}, out: protocol.Changes{}, orOut: protocol.FileDiff{},
		},
		route{
			pattern: "GET /api/v1/shared-sessions/{id}/attachments", summary: "Lista os anexos da sessão a quem acompanha", handler: s.handleSharedAttachments,
			note: "Só se o dono deixou, e só os da sessão do convite, os mais novos primeiro. Um programa da sandbox também pode pôr arquivos ali.", out: sharedAttachments{},
		},
		route{
			pattern: "GET /api/v1/shared-sessions/{id}/attachments/{file}", summary: "Baixa um anexo", handler: s.handleSharedAttachment, media: "application/octet-stream",
			note: "Sempre como arquivo, sem dizer o tipo: a plataforma não verifica o conteúdo. Se o acesso acaba no meio, a conexão é abortada.",
		},
		route{
			pattern: "POST /api/v1/shared-sessions/{id}/preview", summary: "Abre a aplicação no navegador de quem acompanha", handler: s.handleSharedPreview,
			note: "Só se o dono deixou, e só a porta que ele escolheu. O link serve uma vez, em até um minuto, a quem o usar primeiro: não o repasse. O endereço que ele abre é só desta pessoa.", out: previewLinkView{},
		},
		route{
			pattern: "GET /api/v1/shared-sessions/{id}/preview", summary: "Endereço fixo da aplicação de um convite", handler: s.handleOpenSharedPreview, ownLogin: true,
			note: "Para o navegador: redireciona ao link ou responde uma página que diz por que não abre.", status: http.StatusSeeOther,
		},
	)
}

type sharedAttachments struct {
	Attachments []protocol.Attachment `json:"attachments"`
}

func (s *Server) handleShareAccess(w http.ResponseWriter, r *http.Request) {
	var req sharing.AccessRequest
	if DecodeJSON(w, r, &req) {
		respondEmpty(w, s.sharing.SetAccess(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("name"), req))
	}
}

func (s *Server) handleSharedChanges(w http.ResponseWriter, r *http.Request) {
	signedIn := s.signedIn(r)
	got, err := s.sharing.Changes(r.Context(), UserFrom(r), r.PathValue("id"), r.URL.Query().Get("path"), signedIn)
	respondGuest(w, got, err)
}

func (s *Server) handleSharedAttachments(w http.ResponseWriter, r *http.Request) {
	signedIn := s.signedIn(r)
	list, err := s.sharing.Attachments(r.Context(), UserFrom(r), r.PathValue("id"), signedIn)
	respondGuest(w, sharedAttachments{list}, err)
}

// respondGuest responde a quem foi convidado. Nada do que é de outra pessoa fica no
// navegador depois que o acesso acaba.
func respondGuest(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		writeGuestError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// writeGuestError é writeDomainError para o fim de um acesso, com o motivo.
func writeGuestError(w http.ResponseWriter, err error) {
	why, ended := errors.AsType[sharing.Reason](err)
	if !ended {
		writeDomainError(w, err)
		return
	}
	status, code := http.StatusForbidden, "access_ended"
	switch why {
	case sharing.Unavailable:
		status, code = http.StatusServiceUnavailable, "access_unconfirmed"
	case sharing.TooManyReads:
		status, code = http.StatusTooManyRequests, "too_many_reads"
	}
	writeError(w, status, code, string(why))
}

// handleSharedAttachment entrega um anexo a quem acompanha. O conteúdo é de quem o enviou:
// o navegador só o guarda, sem adivinhar o tipo nem rodar nada na origem da plataforma.
func (s *Server) handleSharedAttachment(w http.ResponseWriter, r *http.Request) {
	signedIn := s.signedIn(r)
	file, err := s.sharing.Download(r.Context(), UserFrom(r), r.PathValue("id"), r.PathValue("file"), signedIn)
	if err != nil {
		respondGuest(w, nil, err)
		return
	}
	defer file.Close()
	defer file.Body.Close()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Name}))
	h.Set("Content-Length", strconv.FormatInt(file.Size, 10))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
	if err := deliver(w, file); err != nil {
		s.log.InfoContext(r.Context(), "anexo interrompido", "sandbox", file.SandboxID, "motivo", err)
		panic(http.ErrAbortHandler) // sem o fim, o navegador não toma um pedaço pelo arquivo
	}
}

// deliver copia o anexo enquanto o acesso durar. O fim dele interrompe também a escrita que
// espera por um navegador lento.
func deliver(w http.ResponseWriter, file *sharing.Download) error {
	out := http.NewResponseController(w)
	stop := context.AfterFunc(file, func() { _ = out.SetWriteDeadline(time.Now()) })
	defer stop()
	buf := make([]byte, downloadChunk)
	for left := file.Size; left > 0; {
		n, err := io.ReadFull(file.Body, buf[:min(left, downloadChunk)])
		if err != nil {
			return errors.Join(context.Cause(file), err)
		}
		// Nesta ordem: se o acesso acabar depois da conferência, o prazo que vale é o dele.
		_ = out.SetWriteDeadline(time.Now().Add(downloadWrite))
		if file.Err() != nil {
			return context.Cause(file)
		}
		if _, err := w.Write(buf[:n]); err != nil {
			return errors.Join(context.Cause(file), err)
		}
		left -= int64(n)
	}
	if err := out.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	if !stop() { // acabou junto com o último pedaço: a conexão já tem o prazo vencido
		return context.Cause(file)
	}
	_ = out.SetWriteDeadline(time.Time{}) // a conexão serve ao próximo pedido
	return nil
}
