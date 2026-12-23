package gitlab

import (
	"context"
	"errors"
	"fmt"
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

// OpenChanges procura os MRs abertos do branch. O de um fork pode ter um com o mesmo nome:
// ele vem marcado.
func (c *Client) OpenChanges(ctx context.Context, base, token, project, branch string) ([]scm.Change, error) {
	var list []struct {
		IID          int    `json:"iid"`
		Title        string `json:"title"`
		WebURL       string `json:"web_url"`
		SourceBranch string `json:"source_branch"`
		SourceID     int    `json:"source_project_id"`
		TargetID     int    `json:"target_project_id"`
	}
	query := url.Values{"state": {"opened"}, "source_branch": {branch}, "order_by": {"created_at"}, "sort": {"desc"}, "per_page": {"100"}}
	if err := c.do(ctx, base, token, http.MethodGet, "/projects/"+url.PathEscape(project)+"/merge_requests?"+query.Encode(), nil, &list); err != nil {
		return nil, err
	}
	out := []scm.Change{}
	for _, mr := range list {
		out = append(out, scm.Change{IID: mr.IID, Title: mr.Title, URL: mr.WebURL, SourceBranch: mr.SourceBranch, Open: true, Fork: mr.SourceID != mr.TargetID})
	}
	return out, nil
}

// ChangePath é o caminho da página do MR.
func (c *Client) ChangePath(project string, iid int) string {
	return fmt.Sprintf("%s/-/merge_requests/%d", project, iid)
}

// maxNotePages é quantas páginas de comentários se leem: mil comentários, dos mais novos.
const maxNotePages = 10

var errManyNotes = errors.New("o MR tem comentários demais para conferir se o print já saiu")

// Mentions procura o texto nos comentários do MR.
func (c *Client) Mentions(ctx context.Context, base, token, project string, iid int, text string) (bool, error) {
	const perPage = 100
	for page := 1; page <= maxNotePages; page++ {
		var notes []struct {
			Body string `json:"body"`
		}
		path := fmt.Sprintf("%s/notes?order_by=created_at&sort=desc&page=%d&per_page=%d", changePath(project, iid), page, perPage)
		if err := c.do(ctx, base, token, http.MethodGet, path, nil, &notes); err != nil {
			return false, err
		}
		for _, n := range notes {
			if strings.Contains(n.Body, text) {
				return true, nil
			}
		}
		if len(notes) < perPage {
			return false, nil
		}
	}
	return false, errManyNotes
}
