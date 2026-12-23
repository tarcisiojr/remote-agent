package cptest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/controlplane/scm"
)

// newAppKey gera uma chave uma vez por processo: cada uma leva um tempo.
func newAppKey() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
}

var appKey, otherKey = sync.OnceValue(newAppKey), sync.OnceValue(newAppKey)

func asPEM(key *rsa.PrivateKey) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

// AppPEM é a chave privada do GitHub App simulado.
func AppPEM() string { return asPEM(appKey()) }

// OtherPEM é uma chave que o servidor simulado não conhece.
func OtherPEM() string { return asPEM(otherKey()) }

// AppInstall é uma instalação do GitHub App simulado.
type AppInstall struct {
	Account     string
	Suspended   bool
	Permissions scm.Permissions
	// Repos são os repositórios dela e o acesso de cada pessoa: "admin" ou "write".
	Repos map[string]map[string]string
}

// AppToken é um token que o servidor simulado emitiu para uma instalação.
type AppToken struct {
	Repo        string
	RepoID      int64
	Permissions scm.Permissions

	value        string
	installation int64
	expires      time.Time
}

// githubApp é o App do servidor simulado.
type githubApp struct {
	slug   string
	broken int
	// personBroken é o status de quem lê as próprias instalações, e personReads, quantas
	// páginas de repositórios as pessoas leram.
	personBroken, personReads int
	// ids são os números dos repositórios, dados na primeira vez em que aparecem.
	ids      map[string]int64
	installs map[int64]AppInstall
	tokens   []AppToken
	revoked  int
}

// InstallApp instala o App, ou muda a instalação que já tem este número.
func (s *OAuthServer) InstallApp(id int64, in AppInstall) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.app.installs == nil {
		s.app.installs = map[int64]AppInstall{}
	}
	s.app.installs[id] = in
	for repo := range in.Repos {
		if s.app.ids[repo] == 0 {
			s.numberRepo(repo)
		}
	}
}

func (s *OAuthServer) numberRepo(repo string) {
	if s.app.ids == nil {
		s.app.ids = map[string]int64{}
	}
	s.seq++
	s.app.ids[repo] = 9_000_000_000 + int64(s.seq)
}

// RecreateRepo põe outro repositório no mesmo endereço.
func (s *OAuthServer) RecreateRepo(repo string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.numberRepo(repo)
}

// RenameRepo muda o endereço do repositório em todas as instalações.
func (s *OAuthServer) RenameRepo(from, to string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.app.ids[to] = s.app.ids[from]
	delete(s.app.ids, from)
	for _, in := range s.app.installs {
		if people, ok := in.Repos[from]; ok {
			in.Repos[to] = people
			delete(in.Repos, from)
		}
	}
}

// BreakPerson faz a leitura das instalações de uma pessoa responder status; 0 volta ao normal.
func (s *OAuthServer) BreakPerson(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.app.personBroken = status
}

// PersonReads é quantas páginas de repositórios as pessoas leram.
func (s *OAuthServer) PersonReads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.app.personReads
}

// UninstallApp tira a instalação, e os tokens dela deixam de valer.
func (s *OAuthServer) UninstallApp(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.app.installs, id)
}

// RenameApp muda o nome do App.
func (s *OAuthServer) RenameApp(slug string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.app.slug = slug
}

// BreakApp faz os pedidos assinados pelo App responderem status; 0 volta ao normal.
func (s *OAuthServer) BreakApp(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.app.broken = status
}

// DropAppTokens derruba os tokens emitidos: o próximo uso de cada um leva 401.
func (s *OAuthServer) DropAppTokens() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.app.tokens {
		s.app.tokens[i].expires = time.Time{}
	}
}

// AppTokens são os tokens emitidos, na ordem, e quantos a plataforma encerrou.
func (s *OAuthServer) AppTokens() (issued []AppToken, revoked int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.app.tokens), s.app.revoked
}

// ValidAppToken diz se o token vale agora para o repositório.
func (s *OAuthServer) ValidAppToken(value, repo string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appAnswer(value, repo) == http.StatusOK
}

// appAnswer é o que o servidor responde a quem usa o token no repositório.
func (s *OAuthServer) appAnswer(value, repo string) int {
	i := slices.IndexFunc(s.app.tokens, func(t AppToken) bool { return t.value == value && s.Now().Before(t.expires) })
	if i < 0 {
		return http.StatusUnauthorized
	}
	in, ok := s.app.installs[s.app.tokens[i].installation]
	switch {
	case !ok:
		return http.StatusUnauthorized
	case in.Suspended:
		return http.StatusForbidden
	case s.app.tokens[i].RepoID != s.app.ids[repo] || in.Repos[repo] == nil:
		return http.StatusNotFound
	}
	return http.StatusOK
}

// signedByApp confere o JWT como o GitHub: a assinatura, quem assina e a validade.
func signedByApp(token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err != nil || rsa.VerifyPKCS1v15(&appKey().PublicKey, crypto.SHA256, sum[:], signature) != nil {
		return false
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Iss      string
		Iat, Exp int64
	}
	now := time.Now().Unix()
	return json.Unmarshal(raw, &claims) == nil && claims.Iss == OAuthClientID && claims.Iat <= now && claims.Exp > now && claims.Exp-now <= 600
}

// serveApp atende as rotas do App; false, a rota não é dele.
func (s *OAuthServer) serveApp(r *http.Request, access string, reply func(int, any)) bool {
	path, ours := strings.CutPrefix(r.URL.Path, "/api/v3/")
	repo, git := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".git/info/refs")
	if !s.GitHub || !ours && !git {
		return false
	}
	if s.BeforeApp != nil && strings.HasPrefix(path, "app/") {
		s.BeforeApp()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	refuse := func(status int) { reply(status, map[string]string{"message": http.StatusText(status)}) }
	if git {
		_, password, _ := r.BasicAuth()
		reply(s.appAnswer(password, repo), "refs de "+repo)
		return true
	}
	parts := strings.Split(path, "/")
	switch {
	case parts[0] == "app":
		if s.app.broken != 0 {
			refuse(s.app.broken)
		} else if !signedByApp(access) {
			refuse(http.StatusUnauthorized)
		} else {
			s.serveSigned(r, parts, reply, refuse)
		}
	case strings.HasPrefix(path, "user/installations"):
		g := s.find(access)
		if g == nil {
			refuse(http.StatusUnauthorized)
			return true
		}
		s.servePerson(r, g.username, parts, reply, refuse)
	case path == "installation/token" && r.Method == http.MethodDelete:
		s.app.revoked++
		s.app.tokens = slices.DeleteFunc(s.app.tokens, func(t AppToken) bool { return t.value == access })
		reply(http.StatusNoContent, nil)
	case parts[0] == "repos" && len(parts) > 2:
		if status := s.appAnswer(access, parts[1]+"/"+parts[2]); status != http.StatusOK {
			refuse(status)
			return true
		}
		reply(http.StatusOK, map[string]any{"default_branch": "main"})
	default:
		return false
	}
	return true
}

func (s *OAuthServer) serveSigned(r *http.Request, parts []string, reply func(int, any), refuse func(int)) {
	if len(parts) == 1 {
		reply(http.StatusOK, map[string]string{"slug": s.app.slug})
		return
	}
	id, _ := strconv.ParseInt(parts[2], 10, 64)
	in, ok := s.app.installs[id]
	switch {
	case !ok:
		refuse(http.StatusNotFound)
	case len(parts) == 3:
		reply(http.StatusOK, s.installJSON(id, in))
	case in.Suspended:
		refuse(http.StatusForbidden)
	default:
		var ask struct {
			RepositoryIDs []int64 `json:"repository_ids"`
			Permissions   scm.Permissions
		}
		_ = json.NewDecoder(r.Body).Decode(&ask)
		repo := ""
		for path, number := range s.app.ids {
			if len(ask.RepositoryIDs) == 1 && number == ask.RepositoryIDs[0] {
				repo = path
			}
		}
		if in.Repos[repo] == nil {
			refuse(http.StatusUnprocessableEntity)
			return
		}
		s.seq++
		t := AppToken{Repo: repo, RepoID: s.app.ids[repo], Permissions: ask.Permissions, value: "ghs_" + strconv.Itoa(s.seq), installation: id, expires: s.Now().Add(time.Hour)}
		s.app.tokens = append(s.app.tokens, t)
		reply(http.StatusCreated, map[string]any{"token": t.value, "expires_at": t.expires, "repositories": []any{map[string]any{"id": t.RepoID, "full_name": repo}}})
	}
}

func (s *OAuthServer) installJSON(id int64, in AppInstall) map[string]any {
	out := map[string]any{"id": id, "app_slug": s.app.slug, "account": map[string]string{"login": in.Account, "type": "Organization"}, "permissions": in.Permissions, "suspended_at": nil}
	if in.Suspended {
		out["suspended_at"] = s.Now()
	}
	return out
}

func (s *OAuthServer) servePerson(r *http.Request, username string, parts []string, reply func(int, any), refuse func(int)) {
	mine := func(in AppInstall) []string {
		out := []string{}
		for repo, people := range in.Repos {
			if people[username] != "" {
				out = append(out, repo)
			}
		}
		slices.Sort(out)
		return out
	}
	if s.app.personBroken != 0 {
		refuse(s.app.personBroken)
		return
	}
	if len(parts) == 2 {
		list := []any{}
		for id, in := range s.app.installs {
			if len(mine(in)) > 0 {
				list = append(list, s.installJSON(id, in))
			}
		}
		reply(http.StatusOK, map[string]any{"installations": list})
		return
	}
	s.app.personReads++
	id, _ := strconv.ParseInt(parts[2], 10, 64)
	in := s.app.installs[id]
	repos := mine(in)
	if len(repos) == 0 {
		refuse(http.StatusNotFound)
		return
	}
	const size = 100
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	start := min((page-1)*size, len(repos))
	list := []any{}
	for _, repo := range repos[start:min(start+size, len(repos))] {
		list = append(list, map[string]any{"id": s.app.ids[repo], "full_name": repo, "permissions": map[string]bool{"admin": in.Repos[repo][username] == "admin"}})
	}
	reply(http.StatusOK, map[string]any{"repositories": list})
}
