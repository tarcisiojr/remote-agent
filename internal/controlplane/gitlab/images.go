package gitlab

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"remote-agents/internal/controlplane/scm"
)

// uploadAddress é o endereço de um envio, relativo ao projeto. Só o que tem esta forma
// entra num comentário.
var uploadAddress = regexp.MustCompile(`^/uploads/[0-9a-f]{32}/[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ImageAudience lê a visibilidade do projeto. Fora de um projeto público, o GitLab confere
// quem pede a imagem, a menos que o projeto desligue isso ou a versão não tenha a opção.
func (c *Client) ImageAudience(ctx context.Context, base, token, project string) (scm.Audience, error) {
	var p struct {
		Visibility string `json:"visibility"`
		Checked    *bool  `json:"enforce_auth_checks_on_uploads"`
	}
	if err := c.do(ctx, base, token, http.MethodGet, "/projects/"+url.PathEscape(project), nil, &p); err != nil {
		return "", err
	}
	checked := p.Checked != nil && *p.Checked
	switch {
	case p.Visibility == "private" && checked:
		return scm.AudienceProject, nil
	case p.Visibility == "internal" && checked:
		return scm.AudienceInternal, nil
	case p.Visibility == "private" || p.Visibility == "internal":
		return scm.AudienceLink, nil
	}
	return scm.AudiencePublic, nil // também quando ele não diz: na dúvida, o mais aberto
}

// UploadImage envia a imagem ao projeto.
func (c *Client) UploadImage(ctx context.Context, base, token, project string, img scm.Image) (string, error) {
	var out struct {
		URL string `json:"url"`
	}
	header := http.Header{}
	header.Set("PRIVATE-TOKEN", token)
	endpoint := strings.TrimRight(base, "/") + "/api/v4/projects/" + url.PathEscape(project) + "/uploads"
	if err := c.api.DoFile(ctx, endpoint, header, "file", img, &out); err != nil {
		return "", err
	}
	if !uploadAddress.MatchString(out.URL) {
		return "", scm.ErrUploadAddress
	}
	return out.URL, nil
}

// DropImage apaga o envio. O GitLab só deixa quem administra o projeto.
func (c *Client) DropImage(ctx context.Context, base, token, project, address string) error {
	if !uploadAddress.MatchString(address) {
		return scm.ErrUploadAddress
	}
	return c.do(ctx, base, token, http.MethodDelete, "/projects/"+url.PathEscape(project)+address, nil, nil)
}
