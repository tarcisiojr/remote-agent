package github

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"remote-agents/internal/controlplane/scm"
)

// resolver anota o que cada operação pede.
type resolver struct {
	asked   string
	refused int
	why     error
}

func (r *resolver) Resolve(_ context.Context, _, project string, access scm.RepoAccess) (string, error) {
	r.asked = project + " " + fmt.Sprint(map[string]string(access.Need))
	return "ghs_curto", nil
}

func (r *resolver) Refused(context.Context, string, string, scm.RepoAccess) error {
	r.refused++
	return r.why
}

func (r *resolver) Report(context.Context, string, []string) (scm.TokenReport, error) {
	return scm.TokenReport{Kind: "instalação"}, nil
}

// Cada operação usa um token do repositório com a permissão dela, e a que o GitHub nega
// confere a instalação. Um método novo do conector sem linha aqui falha.
func TestPermissaoDeCadaOperacao(t *testing.T) {
	status := http.StatusNotFound
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ghs_curto" {
			t.Errorf("%s foi com %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"message":"Not Found"}`))
	}))
	defer ts.Close()
	who, refs := &resolver{why: errors.New("a instalação foi suspensa")}, scm.NewReferences()
	refs.Use(who)
	client := NewWithHTTP(ts.Client())
	c := WithInstallations(Provider(ts.URL, client), client, refs).Client
	ctx, ref, base, repo := context.Background(), scm.NewRef("x"), ts.URL, "acme/api"
	only := func(_ any, err error) error { return err }
	const code, pulls, issues, boards = "map[contents:read]", "map[pull_requests:write]", "map[issues:write]", "map[issues:read organization_projects:read]"
	const readPulls, readIssues, moves, actions, repoOnly = "map[pull_requests:read]", "map[issues:read]", "map[issues:read organization_projects:write]", "map[actions:read]", "map[metadata:read]"
	calls := map[string]struct {
		want string
		do   func() error
	}{
		"CreateMergeRequest":  {pulls, func() error { return only(c.CreateMergeRequest(ctx, base, ref, repo, scm.MergeRequest{})) }},
		"CommentIssue":        {issues, func() error { return c.CommentIssue(ctx, base, ref, repo, 1, "x") }},
		"GetIssue":            {readIssues, func() error { return only(c.GetIssue(ctx, base, ref, repo, 1)) }},
		"ClosingChanges":      {"map[issues:read pull_requests:read]", func() error { return only(c.ClosingChanges(ctx, base, ref, repo, 1)) }},
		"UpdateIssue":         {issues, func() error { return c.UpdateIssue(ctx, base, ref, repo, 1, scm.IssueChange{AddLabels: []string{"x"}}) }},
		"CommentMergeRequest": {pulls, func() error { return c.CommentMergeRequest(ctx, base, ref, repo, 1, "x") }},
		"LabelMergeRequest":   {pulls, func() error { return c.LabelMergeRequest(ctx, base, ref, repo, 1, "x") }},
		"MergeRequestBranch":  {readPulls, func() error { return only(c.MergeRequestBranch(ctx, base, ref, repo, 1)) }},
		"OpenChanges":         {readPulls, func() error { return only(c.OpenChanges(ctx, base, ref, repo, "x")) }},
		"DefaultBranch":       {repoOnly, func() error { return only(c.DefaultBranch(ctx, base, ref, repo)) }},
		"MoveIssue":           {moves, func() error { return only(c.MoveIssue(ctx, base, ref, repo, 1, "Feito")) }},
		"Boards":              {boards, func() error { return only(c.Boards(ctx, base, ref, repo)) }},
		"Board":               {boards, func() error { return only(c.Board(ctx, base, ref, repo, "P")) }},
		"Cards":               {boards, func() error { return only(c.Cards(ctx, base, ref, repo, "P", "a")) }},
		"Card":                {boards, func() error { return only(c.Card(ctx, base, ref, repo, "P", 1)) }},
		"PlaceCard":           {moves, func() error { return only(c.PlaceCard(ctx, base, ref, repo, "P", 1, "a", false)) }},
		"CardMover":           {boards, func() error { return only(c.CardMover(ctx, base, ref, repo, "P", 1, scm.Column{}, false)) }},
		"GetChange":           {readPulls, func() error { return only(c.GetChange(ctx, base, ref, repo, 1)) }},
		"ChangeFiles":         {readPulls, func() error { return only(c.ChangeFiles(ctx, base, ref, repo, 1, 10)) }},
		"PutChangeNote":       {pulls, func() error { return only(c.PutChangeNote(ctx, base, ref, repo, 1, "", "x")) }},
		"PutLineComment": {"map[contents:read pull_requests:write]", func() error {
			return only(c.PutLineComment(ctx, base, ref, repo, scm.Change{}, scm.LineComment{}))
		}},
		"Maintains":       {repoOnly, func() error { return only(c.Maintains(ctx, base, ref, repo, "ana")) }},
		"GetChecks":       {actions, func() error { return only(c.GetChecks(ctx, base, ref, repo, scm.Change{})) }},
		"JobLog":          {actions, func() error { return only(c.JobLog(ctx, base, ref, repo, "1", 10)) }},
		"PipelineVersion": {code, func() error { return only(c.PipelineVersion(ctx, base, ref, repo, "abc")) }},
	}
	apart := map[string]bool{"CurrentUser": true, "SearchRepositories": true, "Permissions": true, "ThreadsBlockMerge": true}
	methods := reflect.TypeFor[scm.Client]()
	for i := range methods.NumMethod() {
		name := methods.Method(i).Name
		call, ok := calls[name]
		if !ok {
			if !apart[name] {
				t.Errorf("%s: diga a permissão que ela pede a uma instalação", name)
			}
			continue
		}
		who.asked, who.refused = "", 0
		err := call.do()
		if who.asked != repo+" "+call.want {
			t.Errorf("%s pediu %s, esperado %s", name, who.asked, call.want)
		}
		// Onde um 404 é resposta, e não recusa, a operação segue.
		if who.refused > 0 && !errors.Is(err, who.why) {
			t.Errorf("%s: a recusa não disse o motivo: %v", name, err)
		}
	}
	status = http.StatusBadGateway
	who.refused = 0
	if err := calls["GetIssue"].do(); err == nil || who.refused != 0 {
		t.Errorf("fora do ar não é recusa: %v", err)
	}
	status = http.StatusNotFound
	if blocks, _ := c.ThreadsBlockMerge(ctx, base, ref, repo, "main"); !blocks || who.asked != repo+" "+code {
		t.Errorf("na dúvida, as conversas travam o merge: %v", who.asked)
	}
	if report, err := c.Permissions(ctx, base, ref, nil); err != nil || report.Kind != "instalação" {
		t.Errorf("%+v %v", report, err)
	}
}

func pemOf(kind string, der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))
}

func TestTokenDaInstalacao(t *testing.T) {
	private, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, _ := x509.MarshalPKCS8PrivateKey(private)
	curve, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	other, _ := x509.MarshalPKCS8PrivateKey(curve)
	good := pemOf("RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(private))
	for name, c := range map[string]struct {
		pem string
		ok  bool
	}{
		"como o GitHub entrega": {good, true},
		"com espaços em volta":  {"\n " + good + "\n", true},
		"convertida":            {pemOf("PRIVATE KEY", pkcs8), true},
		"de outro tipo":         {pemOf("PRIVATE KEY", other), false},
		"estragada":             {pemOf("RSA PRIVATE KEY", []byte("x")), false},
		"sem PEM":               {"texto", false},
	} {
		if signed, err := assertion(scm.AppKey{ClientID: "app", PEM: c.pem}, time.Now()); (err == nil) != c.ok || c.ok && strings.Count(signed, ".") != 2 || !c.ok && !errors.Is(err, scm.ErrBadKey) {
			t.Errorf("chave %s: %v", name, err)
		}
	}

	status, answer, revoked := http.StatusCreated, "", 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			revoked++
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer ts.Close()
	c, key := NewWithHTTP(ts.Client()), scm.AppKey{BaseURL: ts.URL, ClientID: "app", PEM: good}
	ask := func(project string) (scm.RepoToken, error) {
		return c.RepoToken(context.Background(), key, 7, 5, project, scm.Permissions{"contents": "read"})
	}
	answer = `{"token":"ghs_1","expires_at":"2030-01-01T00:00:00Z","repositories":[{"id":5,"full_name":"Acme/API"}]}`
	if token, err := ask("acme/api"); err != nil || token.Value != "ghs_1" || token.ExpiresAt.Year() != 2030 {
		t.Errorf("%+v %v", token, err)
	}
	// O número é o do repositório provado: em outro endereço, o token não sai.
	if _, err := ask("outra/api"); !errors.Is(err, scm.ErrReplaced) || revoked != 1 {
		t.Errorf("em outro endereço: %v, %d encerrados", err, revoked)
	}
	answer = strings.Replace(answer, `"id":5`, `"id":6`, 1)
	if _, err := ask("acme/api"); !errors.Is(err, scm.ErrOutside) || revoked != 2 {
		t.Errorf("outro repositório: %v, %d encerrados", err, revoked)
	}
	if _, err := ask("acme"); err == nil {
		t.Error("caminho inválido")
	}
	answer = `{}`
	if _, err := ask("acme/api"); err == nil {
		t.Error("resposta sem token")
	}
	status = http.StatusUnprocessableEntity
	if _, err := ask("acme/api"); !errors.Is(err, scm.ErrOutside) {
		t.Errorf("fora da instalação: %v", err)
	}
	status = http.StatusBadGateway
	if _, err := ask("acme/api"); err == nil || errors.Is(err, scm.ErrOutside) {
		t.Errorf("fora do ar: %v", err)
	}
	key.PEM = "x"
	if _, err := c.AppSlug(context.Background(), key); !errors.Is(err, scm.ErrBadKey) {
		t.Errorf("chave que não é uma: %v", err)
	}
}

// A permissão de Projects é da organização inteira: a conta por App só vê e mexe nos quadros
// ligados ao repositório que alguém provou administrar.
func TestQuadrosDaContaPorInstalacao(t *testing.T) {
	const board = `"title":"Quadro","field":{"id":"F","options":[{"id":"a","name":"Fila"},{"id":"b","name":"Feito"}]}`
	const linked, foreign = `{"id":"NOSSO",` + board + `}`, `{"id":"RH",` + board + `}`
	links, items, writes := linked, `{"id":"I1","project":`+linked+`},{"id":"I2","project":`+foreign+`}`, []string{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var q struct {
			Query     string
			Variables map[string]any
		}
		_ = json.Unmarshal(raw, &q)
		answer := `{}`
		switch {
		case strings.Contains(q.Query, "mutation"):
			writes = append(writes, fmt.Sprint(q.Variables["project"]))
		case strings.Contains(q.Query, "repositoryOwner"):
			answer = `{"repositoryOwner":{"projectsV2":{"nodes":[` + linked + "," + foreign + `]}}}`
		case strings.Contains(q.Query, "projectItems"):
			answer = `{"repository":{"issue":{"state":"OPEN","projectItems":{"nodes":[` + items + `]}}}}`
		case strings.Contains(q.Query, "timelineItems"):
			answer = `{"repository":{"issue":{"timelineItems":{"nodes":[]}}}}`
		case strings.Contains(q.Query, "repository(owner"):
			answer = `{"repository":{"projectsV2":{"nodes":[` + links + `]}}}`
		case strings.Contains(q.Query, "items(first"):
			answer = `{"node":{"items":{"nodes":[],"pageInfo":{}}}}`
		case strings.Contains(q.Query, "node(id"):
			answer = fmt.Sprintf(`{"node":{"id":%q,%s}}`, q.Variables["board"], board)
		}
		_, _ = w.Write([]byte(`{"data":` + answer + `}`))
	}))
	defer ts.Close()
	refs := scm.NewReferences()
	refs.Use(&resolver{})
	client := NewWithHTTP(ts.Client())
	c := WithInstallations(Provider(ts.URL, client), client, refs).Client
	ctx, ref, base, repo := context.Background(), scm.NewRef("x"), ts.URL, "acme/api"
	if boards, err := c.Boards(ctx, base, ref, repo); err != nil || len(boards) != 1 || boards[0].ID != "NOSSO" {
		t.Errorf("só os ligados: %+v %v", boards, err)
	}
	if boards, err := c.Boards(ctx, base, "ghp_da_pessoa", repo); err != nil || len(boards) != 2 {
		t.Errorf("a conta de uma pessoa vê os que ela alcança: %+v %v", boards, err)
	}
	only := func(_ any, err error) error { return err }
	calls := map[string]func(token, board string) error{
		"Board": func(token, board string) error { return only(c.Board(ctx, base, token, repo, board)) },
		"Cards": func(token, board string) error { return only(c.Cards(ctx, base, token, repo, board, "")) },
		"Card":  func(token, board string) error { return only(c.Card(ctx, base, token, repo, board, 1)) },
		"PlaceCard": func(token, board string) error {
			return only(c.PlaceCard(ctx, base, token, repo, board, 1, "b", false))
		},
		"CardMover": func(token, board string) error {
			return only(c.CardMover(ctx, base, token, repo, board, 1, scm.Column{}, false))
		},
	}
	for name, call := range calls {
		if err := call(ref, "RH"); !errors.Is(err, scm.ErrBoardUnlinked) {
			t.Errorf("%s no quadro de outros: %v", name, err)
		}
		if err := call(ref, "NOSSO"); err != nil {
			t.Errorf("%s no quadro ligado: %v", name, err)
		}
		if err := call("ghp_da_pessoa", "RH"); err != nil {
			t.Errorf("%s com a conta de uma pessoa: %v", name, err)
		}
	}
	writes = nil
	if moved, err := c.MoveIssue(ctx, base, ref, repo, 1, "Feito"); err != nil || len(moved) != 1 || fmt.Sprint(writes) != "[NOSSO]" {
		t.Errorf("mover só no ligado: %v %v %v", moved, writes, err)
	}
	links = ""
	if _, err := c.MoveIssue(ctx, base, ref, repo, 1, "Feito"); !errors.Is(err, scm.ErrBoardUnlinked) || len(writes) != 1 {
		t.Errorf("sem quadro ligado: %v %v", writes, err)
	}
	items = ""
	if _, err := c.MoveIssue(ctx, base, ref, repo, 1, "Feito"); !errors.Is(err, scm.ErrNoBoard) {
		t.Errorf("fora de qualquer quadro: %v", err)
	}
	if moved, err := c.MoveIssue(ctx, base, "ghp_da_pessoa", repo, 1, "Feito"); !errors.Is(err, scm.ErrNoBoard) {
		t.Errorf("a conta de uma pessoa: %v %v", moved, err)
	}
}
