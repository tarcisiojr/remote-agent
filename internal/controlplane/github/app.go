package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"remote-agents/internal/controlplane/scm"
)

var _ scm.Installations = (*Client)(nil)

const (
	// assertionLife é quanto vale cada pedido assinado; o GitHub aceita até 10 minutos.
	assertionLife = 9 * time.Minute
	// clockSkew é a folga para o relógio do GitHub estar atrás do nosso.
	clockSkew = time.Minute
	// minKeyBits recusa uma chave fraca demais para ser a do GitHub.
	minKeyBits = 2048
	appPage    = 100
)

// parseKey lê a chave privada como o GitHub a entrega (PKCS#1) ou convertida (PKCS#8).
func parseKey(raw string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(raw)))
	if block == nil {
		return nil, scm.ErrBadKey
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		other, otherErr := x509.ParsePKCS8PrivateKey(block.Bytes)
		rsaKey, ok := other.(*rsa.PrivateKey)
		if otherErr != nil || !ok {
			return nil, scm.ErrBadKey // o erro da biblioteca poderia citar a chave
		}
		key = rsaKey
	}
	if key.N.BitLen() < minKeyBits {
		return nil, scm.ErrBadKey
	}
	return key, nil
}

// assertion é o JWT com que o App se identifica.
func assertion(key scm.AppKey, now time.Time) (string, error) {
	private, err := parseKey(key.PEM)
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{"iss": key.ClientID, "iat": now.Add(-clockSkew).Unix(), "exp": now.Add(assertionLife).Unix()})
	if err != nil {
		return "", err
	}
	encode := base64.RawURLEncoding.EncodeToString
	signed := encode([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + encode(claims)
	sum := sha256.Sum256([]byte(signed))
	signature, err := rsa.SignPKCS1v15(rand.Reader, private, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signed + "." + encode(signature), nil
}

// asApp faz um pedido em nome do App.
func (c *Client) asApp(ctx context.Context, key scm.AppKey, method, path string, body, out any) error {
	token, err := assertion(key, time.Now())
	if err != nil {
		return err
	}
	return c.do(ctx, key.BaseURL, token, method, path, body, out)
}

// AppSlug confere a chave e devolve o nome do App.
func (c *Client) AppSlug(ctx context.Context, key scm.AppKey) (string, error) {
	var app struct {
		Slug string `json:"slug"`
	}
	err := c.asApp(ctx, key, http.MethodGet, "/app", nil, &app)
	return app.Slug, err
}

// installation é uma instalação como o GitHub a descreve.
type installation struct {
	ID      int64  `json:"id"`
	AppSlug string `json:"app_slug"`
	Account struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"account"`
	Permissions scm.Permissions `json:"permissions"`
	SuspendedAt *time.Time      `json:"suspended_at"`
}

func (in installation) view() scm.Installation {
	return scm.Installation{
		ID: in.ID, Account: in.Account.Login, Personal: in.Account.Type == "User", AppSlug: in.AppSlug,
		Suspended: in.SuspendedAt != nil, Permissions: in.Permissions,
	}
}

func installationPath(id int64) string { return "/app/installations/" + strconv.FormatInt(id, 10) }

// Installation lê uma instalação do App.
func (c *Client) Installation(ctx context.Context, key scm.AppKey, id int64) (scm.Installation, error) {
	var in installation
	err := c.asApp(ctx, key, http.MethodGet, installationPath(id), nil, &in)
	return in.view(), err
}

// RepoToken pede o token de um repositório, pelo número. A resposta diz o caminho dele: se
// outro ocupa o lugar que era o seu, o token não sai.
func (c *Client) RepoToken(ctx context.Context, key scm.AppKey, id, repo int64, project string, ask scm.Permissions) (scm.RepoToken, error) {
	if _, err := repoPath(project); err != nil {
		return scm.RepoToken{}, err
	}
	var out struct {
		Token        string    `json:"token"`
		ExpiresAt    time.Time `json:"expires_at"`
		Repositories []struct {
			ID       int64  `json:"id"`
			FullName string `json:"full_name"`
		} `json:"repositories"`
	}
	body := map[string]any{"repository_ids": []int64{repo}, "permissions": ask}
	err := c.asApp(ctx, key, http.MethodPost, installationPath(id)+"/access_tokens", body, &out)
	if scm.StatusOf(err) == http.StatusUnprocessableEntity {
		return scm.RepoToken{}, fmt.Errorf("%w: %w", scm.ErrOutside, err)
	}
	if err != nil {
		return scm.RepoToken{}, err
	}
	if out.Token == "" {
		return scm.RepoToken{}, errors.New("o GitHub não devolveu o token da instalação")
	}
	refused := error(nil)
	if len(out.Repositories) != 1 || out.Repositories[0].ID != repo {
		refused = scm.ErrOutside
	} else if !strings.EqualFold(out.Repositories[0].FullName, project) {
		refused = scm.ErrReplaced
	}
	if refused != nil {
		_ = c.RevokeRepoToken(ctx, key.BaseURL, out.Token) // vence sozinho em uma hora
		return scm.RepoToken{}, refused
	}
	return scm.RepoToken{Value: out.Token, ExpiresAt: out.ExpiresAt}, nil
}

// RevokeRepoToken encerra o token de uma instalação.
func (c *Client) RevokeRepoToken(ctx context.Context, base, token string) error {
	return c.do(ctx, base, token, http.MethodDelete, "/installation/token", nil, nil)
}

// PersonInstallations são as instalações do App que a pessoa alcança.
func (c *Client) PersonInstallations(ctx context.Context, base, token string) ([]scm.Installation, error) {
	var found struct {
		Installations []installation `json:"installations"`
	}
	err := c.do(ctx, base, token, http.MethodGet, "/user/installations?per_page="+strconv.Itoa(appPage), nil, &found)
	out := make([]scm.Installation, len(found.Installations))
	for i, in := range found.Installations {
		out[i] = in.view()
	}
	return out, err
}

// PersonRepos são os repositórios da instalação com o acesso da pessoa a cada um.
func (c *Client) PersonRepos(ctx context.Context, base, token string, id int64, page int) ([]scm.PersonRepo, bool, error) {
	var found struct {
		Repositories []struct {
			ID          int64  `json:"id"`
			FullName    string `json:"full_name"`
			Permissions struct {
				Admin bool `json:"admin"`
			} `json:"permissions"`
		} `json:"repositories"`
	}
	path := fmt.Sprintf("/user/installations/%d/repositories?per_page=%d&page=%d", id, appPage, page)
	if err := c.do(ctx, base, token, http.MethodGet, path, nil, &found); err != nil {
		return nil, false, err
	}
	out := make([]scm.PersonRepo, len(found.Repositories))
	for i, r := range found.Repositories {
		out[i] = scm.PersonRepo{ID: r.ID, Path: r.FullName, Admin: r.Permissions.Admin}
	}
	return out, len(out) == appPage, nil
}

// InstallationReport diz o que a instalação permite.
func (c *Client) InstallationReport(in scm.Installation, outside []string) scm.TokenReport {
	report := reportOf([]scm.Installation{in}, outside)
	if len(outside) > 0 {
		i := slices.IndexFunc(report.Permissions, func(p scm.Permission) bool { return p.Key == scm.KeyContents })
		report.Permissions[i].Detail += " Se algum mudou de nome ou foi criado de novo, confirme a instalação da conta."
	}
	return report
}
