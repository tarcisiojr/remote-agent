package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestVagasTamanhosEFixadasPelaAPI(t *testing.T) {
	h := newFullHarness(t)
	base := h.ts.URL + "/api/v1"
	admin, c := h.login(t, ops), h.login(t, ana)
	const limits = `{"idleSuspend":3600,"doneSuspend":300,"doneKeep":0,"keepSuspended":2592000,"keepOnMax":7200,"sandboxesPerUser":9,"runningPerUser":1,"pinnedPerUser":1,
		"notesPerHour":30,"eventsPerHour":10,"sizes":[{"name":"Pequeno","cpus":1,"memoryMb":1024}]}`
	if status, got := do(t, admin, http.MethodPost, base+"/limits/preview", limits, csrf); status != http.StatusOK || !strings.Contains(got, `"deleted":0`) {
		t.Fatalf("prévia: %d %s", status, got)
	}
	if status, _ := do(t, c, http.MethodPost, base+"/limits/preview", limits, csrf); status != http.StatusForbidden {
		t.Fatalf("a prévia é do administrador: %d", status)
	}
	if status, got := do(t, admin, http.MethodPut, base+"/limits", limits, csrf); status != http.StatusNoContent {
		t.Fatalf("%d %s", status, got)
	}
	// O que um cliente de antes não manda fica como está, inclusive o catálogo.
	for _, body := range []string{`{"idleSuspend":7200}`, `{"doneSuspend":300}`} {
		if status, got := do(t, admin, http.MethodPut, base+"/limits", body, csrf); status != http.StatusNoContent {
			t.Fatalf("%s: %d %s", body, status, got)
		}
	}
	if l, err := h.svc.Limits(t.Context()); err != nil || l.IdleSuspend != 7200 || l.PinnedPerUser != 1 || l.RunningPerUser != 1 || len(l.Sizes) != 1 {
		t.Fatalf("limites: %+v %v", l, err)
	}
	if status, _ := do(t, admin, http.MethodPut, base+"/limits", `{"sizes":[{"name":"Outro","cpus":2,"memoryMb":2048}]}`, csrf); status != http.StatusNoContent {
		t.Fatal(status)
	}
	if l, _ := h.svc.Limits(t.Context()); len(l.Sizes) != 1 || l.Sizes[0] != (cp.Size{Name: "Outro", CPUs: 2, MemoryMB: 2048}) {
		t.Fatalf("o catálogo novo não herda do antigo: %+v", l.Sizes)
	}
	if status, _ := do(t, admin, http.MethodPut, base+"/limits", `{"sizes":[]}`, csrf); status != http.StatusNoContent {
		t.Fatal(status)
	}
	if l, _ := h.svc.Limits(t.Context()); len(l.Sizes) != 0 {
		t.Fatalf("lista vazia esvazia: %+v", l.Sizes)
	}
	if status, _ := do(t, admin, http.MethodPut, base+"/limits", limits, csrf); status != http.StatusNoContent {
		t.Fatal(status)
	}
	if status, got := do(t, c, http.MethodGet, base+"/policy", "", nil); status != http.StatusOK || !strings.Contains(got, `"keepSuspended":{"value":2592000,"origin":"organization"}`) {
		t.Fatalf("política: %d %s", status, got)
	}
	if status, _ := do(t, c, http.MethodGet, base+"/policy?teamId=alheio", "", nil); status == http.StatusOK {
		t.Fatal("a política de um time alheio não aparece")
	}

	_, body := do(t, c, http.MethodPost, base+"/sandboxes", `{"blueprint":"linux-claude","size":"Pequeno"}`, csrf)
	var sb cp.SandboxView
	if err := json.Unmarshal([]byte(body), &sb); err != nil || sb.Size != "Pequeno" {
		t.Fatalf("%v %s", err, body)
	}
	h.svc.Wait()
	status, body := do(t, c, http.MethodPost, base+"/sandboxes", `{"blueprint":"linux-claude"}`, csrf)
	var refusal errorBody
	_ = json.Unmarshal([]byte(body), &refusal)
	if status != http.StatusConflict || refusal.Error.Code != "running_limit" || len(refusal.Error.Sandboxes) != 1 || refusal.Error.Sandboxes[0].ID != sb.ID {
		t.Fatalf("a recusa traz as ligadas: %d %s", status, body)
	}

	url := base + "/sandboxes/" + sb.ID
	for _, s := range []struct {
		client *http.Client
		body   string
		status int
		want   string
	}{
		{c, `{"pinned":true,"keepOnSeconds":3600,"size":""}`, http.StatusOK, `"pinned":true`},
		{c, `{"keepOnSeconds":7201}`, http.StatusUnprocessableEntity, "até 2h"},
		{c, `{"keepOnSeconds":9223372036854775807}`, http.StatusUnprocessableEntity, "até 2h"},
		{c, `{"keepOnSeconds":-9223372036854775808}`, http.StatusUnprocessableEntity, "até 2h"},
		{c, `{"size":"Enorme"}`, http.StatusUnprocessableEntity, "permitidos"},
		{c, `{"pinned":false,"keepOnSeconds":0}`, http.StatusOK, `"lifecycle":{"suspendAt"`},
		{h.login(t, bia), `{"pinned":true}`, http.StatusNotFound, ""},
		{admin, `{"pinned":true}`, http.StatusNotFound, ""},
	} {
		if status, got := do(t, s.client, http.MethodPatch, url, s.body, csrf); status != s.status || !strings.Contains(got, s.want) {
			t.Errorf("%s: %d %s", s.body, status, got)
		}
	}
}
