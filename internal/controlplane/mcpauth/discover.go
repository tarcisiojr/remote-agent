package mcpauth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/oauthex"

	cp "remote-agents/internal/controlplane"
)

// Login é onde se autoriza o acesso a um servidor MCP, já conferido.
type Login struct {
	// Resource é o servidor MCP como ele se chama no pedido: o token só serve a ele.
	Resource string
	// Issuer é o servidor de autorização; os outros são os endereços dele.
	Issuer, Authorize, Token, Register, Revoke string
	// Scopes é o que o servidor MCP diz precisar.
	Scopes []string
	// Offline diz que ele oferece offline_access, sem o qual alguns não dão a renovação.
	Offline bool
	// Documents diz que ele aceita como client o endereço de um documento.
	Documents bool
	// SaysIssuer diz que a volta sempre traz quem respondeu (RFC 9207).
	SaysIssuer bool
	methods    []string
}

// Host é o endereço em que a pessoa autoriza, para a tela mostrar.
func (l Login) Host() string {
	u, _ := url.Parse(l.Authorize)
	return strings.ToLower(u.Host)
}

// Beyond é para o que o acesso vale, se for mais que o servidor MCP; vazio, é só ele.
func (l Login) Beyond(server string) string {
	of, _ := url.Parse(l.Resource)
	at, _ := url.Parse(server)
	if strings.TrimSuffix(of.Path, "/") == strings.TrimSuffix(at.Path, "/") {
		return ""
	}
	return l.Resource
}

// resourceData é o que um servidor MCP diz do login dele (RFC 9728).
type resourceData struct {
	Resource string   `json:"resource"`
	Servers  []string `json:"authorization_servers"`
	Scopes   []string `json:"scopes_supported"`
}

// issuerData é o que um servidor de autorização diz de si (RFC 8414 ou OpenID Connect).
type issuerData struct {
	Issuer     string   `json:"issuer"`
	Authorize  string   `json:"authorization_endpoint"`
	Token      string   `json:"token_endpoint"`
	Register   string   `json:"registration_endpoint"`
	Revoke     string   `json:"revocation_endpoint"`
	Scopes     []string `json:"scopes_supported"`
	Challenges []string `json:"code_challenge_methods_supported"`
	Methods    []string `json:"token_endpoint_auth_methods_supported"`
	Documents  bool     `json:"client_id_metadata_document_supported"`
	SaysIssuer bool     `json:"authorization_response_iss_parameter_supported"`
}

// probe é o começo de uma conversa com um servidor MCP: sem o token, ele responde 401.
const probe = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"remote-agents","version":"1"}}}`

// Discover pergunta ao servidor MCP onde se faz o login. Se ele aponta vários, vale approved,
// quando está entre eles, ou o primeiro.
func (c *Client) Discover(ctx context.Context, server, approved string) (Login, error) {
	at, err := c.check(server)
	if err != nil {
		return Login{}, err
	}
	metadata, scopes, err := c.challenge(ctx, server)
	if err != nil {
		return Login{}, err
	}
	candidates := []string{metadata}
	if metadata == "" {
		candidates = wellKnown(at, "oauth-protected-resource", false)
	}
	resource, err := first(ctx, c, candidates, func(d resourceData) error {
		if !serves(d.Resource, at) {
			return ErrResource
		}
		if len(d.Servers) == 0 {
			return ErrNoLogin
		}
		return nil
	})
	if err != nil {
		return Login{}, err
	}
	issuer := resource.Servers[0]
	if slices.Contains(resource.Servers, approved) {
		issuer = approved
	}
	login, err := c.issuer(ctx, issuer)
	if err != nil {
		return Login{}, err
	}
	if len(scopes) == 0 {
		scopes = resource.Scopes
	}
	login.Resource, login.Scopes = resource.Resource, cp.CleanMCPScopes(scopes)
	return login, nil
}

// challenge pergunta sem token e lê, na recusa, onde estão os dados do login e o que pedir.
func (c *Client) challenge(ctx context.Context, server string) (metadata string, scopes []string, err error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, server, strings.NewReader(probe))
	if err != nil {
		return "", nil, ErrMetadata
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	status, header, err := c.send(c.post, r, nil)
	if err != nil || status != http.StatusUnauthorized {
		return "", nil, err
	}
	params := Bearer(header)
	return params["resource_metadata"], strings.Fields(params["scope"]), nil
}

// Bearer lê o que um servidor MCP diz ao recusar um token.
func Bearer(h http.Header) map[string]string {
	challenges, _ := oauthex.ParseWWWAuthenticate(h.Values("WWW-Authenticate"))
	for _, one := range challenges {
		if strings.EqualFold(one.Scheme, "bearer") {
			return one.Params
		}
	}
	return nil
}

// wellKnown são os endereços em que procurar o documento name de um servidor, na ordem da
// especificação: com o caminho dele e, sem ser issuer, também na raiz.
func wellKnown(u *url.URL, name string, issuer bool) []string {
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	root := origin(u) + "/.well-known/" + name
	if path == "" {
		return []string{root}
	}
	if issuer {
		return []string{root + path}
	}
	return []string{root + path, root}
}

// first lê o primeiro documento que existe e que ok aceita. Se nenhum serve, o erro é o do
// primeiro que não serviu.
func first[T any](ctx context.Context, c *Client, addresses []string, ok func(T) error) (T, error) {
	why := ErrNoLogin
	for _, address := range addresses {
		var data T // um campo do documento anterior não pode ficar neste
		found, err := c.document(ctx, address, &data)
		if err == nil && !found {
			continue
		}
		if err == nil {
			err = ok(data)
		}
		if err == nil {
			return data, nil
		}
		if errors.Is(why, ErrNoLogin) {
			why = err
		}
	}
	var none T
	return none, why
}

// serves diz se o login declarado é o deste servidor: a mesma origem, e o mesmo caminho ou um
// acima dele.
func serves(resource string, server *url.URL) bool {
	u, err := url.Parse(resource)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || origin(u) != origin(server) {
		return false
	}
	path := strings.TrimSuffix(u.Path, "/")
	return path == strings.TrimSuffix(server.Path, "/") || strings.HasPrefix(server.Path, path+"/")
}

// issuer lê e confere os dados de um servidor de autorização.
func (c *Client) issuer(ctx context.Context, name string) (Login, error) {
	at, err := c.check(name)
	if err != nil || at.RawQuery != "" {
		return Login{}, ErrMetadata
	}
	addresses := append(wellKnown(at, "oauth-authorization-server", true), wellKnown(at, "openid-configuration", true)...)
	if path := strings.TrimSuffix(at.EscapedPath(), "/"); path != "" {
		addresses = append(addresses, origin(at)+path+"/.well-known/openid-configuration")
	}
	data, err := first(ctx, c, addresses, func(data issuerData) error {
		if data.Issuer != name {
			return ErrMetadata
		}
		for i, endpoint := range []string{data.Authorize, data.Token, data.Register, data.Revoke} {
			if endpoint == "" && i >= 2 { // o cadastro e a revogação são opcionais
				continue
			}
			if _, err := c.check(endpoint); err != nil {
				return err
			}
		}
		// Uma página em outra origem pode ser a de um servidor legítimo, que este usaria para
		// receber um código dele: só serve se a volta sempre disser quem respondeu (RFC 9207).
		if page, _ := url.Parse(data.Authorize); origin(page) != origin(at) && !data.SaysIssuer {
			return ErrOrigin
		}
		if !slices.Contains(data.Challenges, "S256") {
			return ErrPKCE
		}
		return nil
	})
	if errors.Is(err, ErrNoLogin) {
		err = ErrMetadata
	}
	return Login{
		Issuer: data.Issuer, Authorize: data.Authorize, Token: data.Token, Register: data.Register, Revoke: data.Revoke,
		Offline: slices.Contains(data.Scopes, offline), Documents: data.Documents, SaysIssuer: data.SaysIssuer, methods: data.Methods,
	}, err
}
