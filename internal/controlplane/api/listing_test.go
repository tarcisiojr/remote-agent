package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

type listAnswer struct {
	Results []map[string]any
	Meta    struct {
		Page struct {
			Limit, Count int
			NextCursor   *string
		}
		Links struct {
			Self string
			Next *string
		}
	}
}

type fruit struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Weight int    `json:"weight"`
	Ripe   bool   `json:"ripe"`
	Note   string `json:"note,omitempty"`
}

var fruitList = listSpec{
	filters: map[string]fieldKind{"name": textField, "weight": numberField, "ripe": boolField},
	sort:    []string{"name", "weight"},
}

func listFruits(t *testing.T, target string, items []fruit) (int, listAnswer, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	writeList(rec, httptest.NewRequest(http.MethodGet, target, nil), fruitList, items)
	var out listAnswer
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, rec.Body.String()
}

func idsOf(a listAnswer) string {
	out := ""
	for _, r := range a.Results {
		out += fmt.Sprint(r["id"])
	}
	return out
}

func TestListaFiltraOrdenaEPagina(t *testing.T) {
	fruits := []fruit{{"a", "uva", 5, true, ""}, {"b", "Manga", 300, false, "x"}, {"c", "kiwi", 80, true, ""}, {"d", "manga rosa", 300, true, ""}}
	for target, want := range map[string]string{
		"/f":                               "abcd",
		"/f?ripe=true":                     "acd",
		"/f?name__like=manga&ripe=true":    "d",
		"/f?name__in=uva,kiwi":             "ac",
		"/f?weight__gte=80&weight__lt=300": "c",
		"/f?_sort=weight:desc,name":        "bdca",
		"/f?_sort=weight":                  "acbd",
		"/f?weight=5":                      "a",
	} {
		if code, got, body := listFruits(t, target, fruits); code != 200 || idsOf(got) != want {
			t.Errorf("%s: %s, esperado %s (%s)", target, idsOf(got), want, body)
		}
	}

	_, first, _ := listFruits(t, "/f?_limit=2&_sort=weight", fruits)
	if idsOf(first) != "ac" || first.Meta.Page.Count != 2 || first.Meta.Links.Next == nil {
		t.Fatalf("primeira página: %+v", first)
	}
	// O último entregue foi apagado: continua de onde ele estava.
	for _, items := range [][]fruit{fruits, {fruits[0], fruits[1], fruits[3]}} {
		_, second, body := listFruits(t, *first.Meta.Links.Next, items)
		if idsOf(second) != "bd" || second.Meta.Page.NextCursor != nil || second.Meta.Links.Next != nil {
			t.Fatalf("segunda página: %s", body)
		}
	}

	_, slim, body := listFruits(t, "/f?_fields=name,note&_limit=2", fruits)
	if len(slim.Results[0]) != 2 || len(slim.Results[1]) != 3 || strings.Contains(body, "weight") {
		t.Fatalf("só os campos pedidos e o id: %s", body)
	}
	if _, _, body := listFruits(t, "/f", nil); !strings.Contains(body, `"results":[]`) || !strings.Contains(body, `"nextCursor":null`) {
		t.Fatalf("lista vazia: %s", body)
	}

	for target, field := range map[string]string{
		"/f?_limit=0": "_limit", "/f?_limit=201": "_limit", "/f?_limit=x": "_limit", "/f?_cursor=!!": "_cursor", "/f?_cursor=e30": "_cursor",
		"/f?_sort=ripe": "_sort", "/f?_sort=name:up": "_sort", "/f?color=red": "color", "/f?_page=2": "_page", "/f?weight__like=1": "weight__like",
		"/f?weight=leve": "weight", "/f?ripe=sim": "ripe", "/f?name__eq=uva": "name__eq", "/f?name=a&name=b": "name", "/f?_fields=cor": "_fields",
		"/f?_fields=": "_fields", "/f?name=%00": "name", "/f?name__in=" + strings.Repeat("a,", 50): "name__in",
		"/f?ripe=true&_cursor=" + url.QueryEscape(*first.Meta.Page.NextCursor): "_cursor",
	} {
		code, _, body := listFruits(t, target, fruits)
		if code != http.StatusBadRequest || !strings.Contains(body, `"field":"`+field+`"`) || !strings.Contains(body, "invalid_parameter") {
			t.Errorf("%s: %d %s", target, code, body)
		}
	}
}

func TestAuditoriaPaginaNoBanco(t *testing.T) {
	h := newHarness(t)
	admin := h.login(t, ops)
	for i := range 5 {
		_ = h.store.AppendAudit(context.Background(), cp.AuditEntry{Actor: "Ana", Action: "teste", Target: fmt.Sprint(i)})
	}
	next, seen := "/api/v1/audit?action=teste&_limit=2&_fields=target", ""
	for range 3 {
		var page listAnswer
		_ = json.Unmarshal([]byte(want(t, admin, "GET", h.ts.URL+next, "", 200)), &page)
		for _, r := range page.Results {
			seen += fmt.Sprint(r["target"])
		}
		if page.Meta.Links.Next == nil {
			next = ""
			break
		}
		next = *page.Meta.Links.Next
	}
	if seen != "43210" || next != "" {
		t.Fatalf("páginas: %q, faltou %q", seen, next)
	}
	want(t, admin, "GET", h.ts.URL+"/api/v1/audit?_sort=at,at", "", 400)
	want(t, admin, "GET", h.ts.URL+"/api/v1/audit?_sort=actor", "", 400)
	want(t, h.login(t, ana), "GET", h.ts.URL+"/api/v1/audit", "", 403)
}

func TestErroDizOCampoEONumeroDoPedido(t *testing.T) {
	h := newHarness(t)
	c := h.login(t, ana)
	for body, field := range map[string]string{`{"cor":1}`: "cor", `{"title":1}`: "title"} {
		out := want(t, c, "POST", h.ts.URL+"/api/v1/sandboxes", body, 400)
		if !strings.Contains(out, `"field":"`+field+`","location":"body"`) {
			t.Errorf("%s: %s", body, out)
		}
	}
	want(t, c, "POST", h.ts.URL+"/api/v1/sandboxes", `{"title":"`+strings.Repeat("a", maxBodySize)+`"}`, 413)
	want(t, c, "GET", h.ts.URL+"/api/v1/nada", "", 404)
	want(t, c, "GET", h.ts.URL+"/api/v1/sandboxes/x?_expand=tudo", "", 400)
	want(t, c, "GET", h.ts.URL+"/api/v1/sandboxes/x?campo=1", "", 400)

	mine := "0b9f1b1e-6f0a-4f5e-9c3b-2f8f0f1f2a3b"
	for sent, same := range map[string]bool{mine: true, "x\"y": false, "": false} {
		req, _ := http.NewRequest("GET", h.ts.URL+"/api/v1/nada", nil)
		req.Header.Set(requestIDHeader, sent)
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := resp.Header.Get(requestIDHeader); !uuidPattern.MatchString(got) || (got == mine) != same {
			t.Errorf("número do pedido para %q: %q", sent, got)
		}
	}
}

// TestDocumentacaoCobreAsRotas evita que uma rota nova fique fora da referência.
func TestDocumentacaoCobreAsRotas(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/development/api-rest.md")
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob("*.go")
	route := regexp.MustCompile(`"((?:GET|POST|PUT|PATCH|DELETE) /api/v1/[^"]+)"`)
	found := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, _ := os.ReadFile(f)
		for _, m := range route.FindAllStringSubmatch(string(src), -1) {
			found++
			if line := "`" + strings.Replace(m[1], "/api/v1", "", 1) + "`"; !strings.Contains(string(doc), line) {
				t.Errorf("falta documentar %s", line)
			}
		}
	}
	if found < 40 {
		t.Fatalf("só %d rotas encontradas; o teste deixou de ver as demais", found)
	}
}
