package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/scm"
)

// withPrint cria uma tarefa da Ana com o MR 9 aberto e dois prints da sessão dela.
func withPrint(t *testing.T, h fullHarness, prints *cp.TriggerPrints) (*http.Client, string) {
	t.Helper()
	ctx := context.Background()
	h.svc.UseBrowser(&pageStub{})
	c := h.login(t, ana)
	account := connect(t, h.harness, c, `{"provider":"gitlab","token":"bom"}`)
	users, _ := h.store.ListUsers(ctx)
	owner, repo := users[0].ID, h.gl.URL+"/grupo/api"
	var shot bytes.Buffer
	if err := errors.Join(
		png.Encode(&shot, image.NewGray(image.Rect(0, 0, 900, 600))),
		h.store.SetOrganization(ctx, cp.Organization{Name: "Acme", Policy: cp.TeamPolicy{Sandbox: cp.SandboxRules{PublishPrints: new(true)}}}),
		h.store.CreateTrigger(ctx, cp.Trigger{ID: "trg-1", Provider: cp.ProviderGitLab, OwnerID: owner, Blueprint: "linux-claude", RepoURL: repo, Prints: prints}),
		h.store.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: owner, Blueprint: "linux-claude", RepoURL: repo, ConnectionID: account, State: cp.StateRunning, Browser: true}, cp.Quota{}),
		h.store.CreateTask(ctx, cp.Task{ID: "tsk-1", TriggerID: "trg-1", OwnerID: owner, SandboxID: "sbx-1", Session: "s1", Project: "grupo/api", IssueIID: 7, Branch: "agent/x", State: cp.TaskRunning}),
		h.store.PutLink(ctx, "sbx-1", cp.Link{Kind: cp.LinkChange, Source: cp.ProviderGitLab, Ref: "!9", URL: h.gl.URL + "/grupo/api/-/merge_requests/9", State: cp.LinkOpen, CreatedAt: time.Now()}),
	); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"prt-1", "prt-2"} {
		if err := h.store.AddPrint(ctx, cp.Print{ID: id, SandboxID: "sbx-1", Session: "s1", Title: "Loja", MediaType: "image/png", CreatedAt: time.Now()}, shot.Bytes(), []byte("miniatura"), 9); err != nil {
			t.Fatal(err)
		}
	}
	return c, h.ts.URL + "/api/v1/sandboxes/sbx-1"
}

func TestDonoPublicaPrintPelaAPI(t *testing.T) {
	h := newFullHarness(t)
	c, url := withPrint(t, h, nil)
	resp, err := c.Get(url + "/prints/prt-1/thumbnail")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/jpeg" || resp.Header.Get("Content-Security-Policy") != "default-src 'none'; sandbox" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("miniatura: %d %v", resp.StatusCode, resp.Header)
	}

	status, body := do(t, c, http.MethodGet, url+"/print-targets", "", nil)
	var targets cp.PrintTargets
	if err := json.Unmarshal([]byte(body), &targets); err != nil || status != http.StatusOK || targets.Audience != "public" || targets.Project != "grupo/api" || len(targets.Targets) != 1 || targets.Targets[0].Title != "Muda a loja" {
		t.Fatalf("destinos: %d %s", status, body)
	}
	for request, want := range map[string]int{
		`{"number":9,"audience":"project"}`:            http.StatusConflict, // não é quem a pessoa leu que veria
		`{"number":8,"audience":"public"}`:             http.StatusConflict, // não é da sandbox
		`{"number":9,"audience":"public","conta":"x"}`: http.StatusBadRequest,
	} {
		if status, body := do(t, c, http.MethodPost, url+"/prints/prt-1/publish", request, csrf); status != want {
			t.Errorf("%s: %d %s", request, status, body)
		}
	}
	if slices.ContainsFunc(h.lab.calls, func(call string) bool { return strings.HasSuffix(call, "/uploads") }) {
		t.Fatal("um pedido recusado não envia a imagem")
	}
	status, body = do(t, c, http.MethodPost, url+"/prints/prt-1/publish", `{"number":9,"audience":"public","alt":"A tela"}`, csrf)
	if status != http.StatusCreated || !strings.Contains(body, `"url":"https://gitlab/mr/9"`) {
		t.Fatalf("publicar: %d %s", status, body)
	}
	if last := h.lab.bodies[len(h.lab.bodies)-1]; !strings.HasPrefix(last, "![A tela](/uploads/0123456789abcdef0123456789abcdef/print.png)") {
		t.Errorf("comentário: %s", last)
	}
	if status, _ := do(t, c, http.MethodPost, url+"/prints/prt-1/publish", `{"number":9,"audience":"public"}`, csrf); status != http.StatusConflict {
		t.Errorf("de novo no mesmo MR: %d", status)
	}
	if _, body := do(t, c, http.MethodGet, url+"/prints", "", nil); !strings.Contains(body, `"posts":[{`) || !strings.Contains(body, `"posts":[]`) {
		t.Errorf("a lista diz onde cada um saiu: %s", body)
	}
}

func TestFerramentaDePublicarPrint(t *testing.T) {
	const tool = "publish_screenshot"
	h := newFullHarness(t)
	withPrint(t, h, &cp.TriggerPrints{Max: 1, Audience: scm.AudiencePublic})
	tools := connectSession(t, h.ts.URL, "sbx-1", "s1")
	if out, failed := callTool(t, tools, tool, map[string]any{"print": "prt-1", "alt": "A tela"}); failed || !strings.Contains(out, "https://gitlab/mr/9") {
		t.Errorf("publicar: %s", out)
	}
	if out, failed := callTool(t, tools, tool, map[string]any{"print": "prt-2", "alt": "A tela"}); !failed || !strings.Contains(out, "o máximo de prints") {
		t.Errorf("acima do limite: %s", out)
	}

	off := newFullHarness(t)
	withPrint(t, off, nil)
	list, err := connectSession(t, off.ts.URL, "sbx-1", "s1").ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, offered := range list.Tools {
		if offered.Name == tool {
			t.Error("sem o gatilho ligar, a ferramenta não existe")
		}
	}
}

func TestQuemVeriaOsPrintsDoGatilho(t *testing.T) {
	h := newFullHarness(t)
	c, _ := withPrint(t, h, nil)
	repo := url.QueryEscape(h.gl.URL + "/grupo/api")
	for path, want := range map[string]int{"/triggers/trg-1/print-audience": http.StatusOK, "/print-audience?repoUrl=" + repo: http.StatusOK, "/print-audience": http.StatusUnprocessableEntity} {
		if status, body := do(t, c, http.MethodGet, h.ts.URL+"/api/v1"+path, "", nil); status != want || want == http.StatusOK && !strings.Contains(body, `"audience":"public"`) {
			t.Errorf("%s: %d %s", path, status, body)
		}
	}
}
