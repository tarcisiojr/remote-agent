package preview

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/ids"
	"remote-agents/internal/protocol"
)

// Este arquivo atende o editor no navegador (ADR 0068): o endereço é de um editor, e não de uma
// sandbox, e o destino no Relay é ele. A conferência, o corte e o cookie são os do dono.

// EditorOpenPath é a rota da plataforma que confere quem abre um editor, com %s o id dele.
const EditorOpenPath = "/api/v1/web-editors/%s/open"

// UseEditors liga os editores no navegador. Chame antes de atender.
func (p *Proxy) UseEditors(check Check) { p.editors = check }

// EditorLink devolve o endereço que abre o editor. Como o do convite, serve uma vez.
func (p *Proxy) EditorLink(v Visitor, id string) (string, error) {
	return p.link(ticket{User: v.User, Login: v.Login, Sandbox: id, Port: protocol.WebEditorPort, Once: ids.Hex(16)})
}

func (d dest) editor() bool { return strings.HasPrefix(d.sandbox, cp.WebEditorPrefix) }

// refuseEditor recusa o que nunca é do editor: outra porta, e o pedido que partiu de outra
// página. O código do workspace pode escrever uma, e ela agiria com o cookie da pessoa.
func (p *Proxy) refuseEditor(w http.ResponseWriter, r *http.Request, port int) bool {
	switch {
	case p.editors == nil || port != protocol.WebEditorPort:
		Page(w, http.StatusNotFound, "Endereço de editor inválido.")
	case foreign(r):
		Page(w, http.StatusForbidden, "Outra página não pode usar o editor. Abra o endereço numa aba.")
	default:
		return false
	}
	return true
}

// editorRefusal responde a quem não pode usar o editor. err nil é quem chegou sem o cookie.
func (p *Proxy) editorRefusal(w http.ResponseWriter, r *http.Request, id string, err error) {
	var off *cp.WebEditorOffError
	var ended *cp.WebEditorEndedError
	switch {
	case err == nil, errors.Is(err, cp.ErrLoginEnded):
		p.unknown(w, r, fmt.Sprintf(EditorOpenPath, id), "Abra o editor pela plataforma, na página da sessão.")
	case errors.As(err, &off):
		Page(w, http.StatusForbidden, EditorEnded(off.Error()))
	case errors.As(err, &ended):
		Page(w, http.StatusGone, EditorEnded(ended.Why))
	case errors.Is(err, cp.ErrConflict):
		Page(w, http.StatusConflict, "O editor não está pronto, ou a sandbox não está ligada. Volte à página da sessão.")
	case refused(err):
		Page(w, http.StatusForbidden, "Este editor não existe mais ou não é seu.")
	default:
		Page(w, http.StatusServiceUnavailable, "Não foi possível confirmar o seu acesso. Tente de novo em instantes.")
	}
}

// EditorEnded é o que a página do editor encerrado diz.
func EditorEnded(why string) string {
	return "O editor foi encerrado: " + why + ". O que você salvou continua no workspace da sandbox."
}

// editorAsset diz se a resposta é um arquivo do próprio editor, que o navegador pode guardar. O
// resto pode ser código da pessoa.
func editorAsset(resp *http.Response) bool {
	path := resp.Request.URL.Path
	return strings.Contains(path, "/static/") && !strings.Contains(path, "vscode-remote-resource")
}
