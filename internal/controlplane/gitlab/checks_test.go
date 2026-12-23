package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

func TestEstadoDoCINoGitLab(t *testing.T) {
	change := scm.Change{IID: 7, Head: "h"}
	pipe := func(sha, ref, status string) string {
		return fmt.Sprintf(`{"head_pipeline":{"id":5,"sha":%q,"ref":%q,"status":%q}}`, sha, ref, status)
	}
	const merge = "refs/merge-requests/7/merge"
	const job = `{"id":%d,"name":"test","web_url":"https://gitlab.com/g/p/-/jobs/1","allow_failure":%v,"failure_reason":%q}`
	jobs := func(list ...string) string { return "[" + strings.Join(list, ",") + "]" }
	for name, c := range map[string]struct {
		mr, jobs, want string
		count          int
	}{
		"sem pipeline":         {`{"head_pipeline":null}`, "", scm.ChecksNone, 0},
		"de um commit antigo":  {pipe("velho", "b", "failed"), "", scm.ChecksNone, 0},
		"de outro MR mesclado": {pipe("m", "refs/merge-requests/8/merge", "failed"), "", scm.ChecksNone, 0},
		"rodando":              {pipe("h", "b", "running"), "", scm.ChecksRunning, 0},
		"passou":               {pipe("h", "b", "success"), "", scm.ChecksPassed, 0},
		"pulado":               {pipe("h", "b", "skipped"), "", scm.ChecksNone, 0},
		"cancelado":            {pipe("h", "b", "canceled"), "", scm.ChecksAborted, 0},
		"falhou":               {pipe("h", "b", "failed"), jobs(fmt.Sprintf(job, 1, false, "script_failure"), fmt.Sprintf(job, 2, false, "runner_system_failure"), fmt.Sprintf(job, 3, true, "script_failure")), scm.ChecksFailed, 1},
		"resultado mesclado":   {pipe("m", merge, "failed"), jobs(fmt.Sprintf(job, 1, false, "")), scm.ChecksFailed, 1},
		"mesclado de antes":    {pipe("m0", merge, "failed"), jobs(fmt.Sprintf(job, 1, false, "")), scm.ChecksNone, 0},
		"sem executor":         {pipe("h", "b", "failed"), jobs(fmt.Sprintf(job, 1, false, "stuck_or_timeout_failure")), scm.ChecksAborted, 0},
		"sem job":              {pipe("h", "b", "failed"), jobs(), scm.ChecksAborted, 0},
	} {
		cl, url, _ := reviewServer(t, map[string]string{
			"GET /merge_requests/7": c.mr, "GET /pipelines/5/jobs": c.jobs,
			"GET /repository/commits/m": `{"parent_ids":["main","h"]}`, "GET /repository/commits/m0": `{"parent_ids":["main","velho"]}`,
		})
		got, err := cl.GetChecks(context.Background(), url, "t", "g/p", change)
		if err != nil || got.State != c.want || len(got.Jobs) != c.count || (got.State == scm.ChecksAborted) != (got.Reason != "") {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	for name, replies := range map[string]map[string]string{
		"sem o MR": nil, "sem os jobs": {"GET /merge_requests/7": pipe("h", "b", "failed")}, "sem o commit": {"GET /merge_requests/7": pipe("m", merge, "failed")},
	} {
		cl, url, _ := reviewServer(t, replies)
		if _, err := cl.GetChecks(context.Background(), url, "t", "g/p", change); err == nil {
			t.Errorf("%s deveria falhar", name)
		}
	}
}

func TestPaginasDoCINoGitLab(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first := r.URL.Query().Get("page") == "1"
		fill := func(item string) string { return "[" + strings.TrimSuffix(strings.Repeat(item+",", 100), ",") + "]" }
		switch {
		case strings.HasSuffix(r.URL.Path, "/jobs") && first:
			_, _ = w.Write([]byte(fill(`{"allow_failure":true}`)))
		case strings.HasSuffix(r.URL.Path, "/jobs"):
			_, _ = w.Write([]byte(`[{"id":9}]`))
		case strings.HasSuffix(r.URL.Path, "/tree") && first:
			_, _ = w.Write([]byte(fill(`{"name":"x"}`)))
		case strings.HasSuffix(r.URL.Path, "/tree"):
			_, _ = w.Write([]byte(`[{"id":"t9","name":"ci"}]`))
		case strings.Contains(r.URL.Path, "/merge_requests/"):
			_, _ = w.Write([]byte(`{"head_pipeline":{"id":5,"sha":"h","status":"failed"}}`))
		default:
			_, _ = w.Write([]byte(`{"blob_id":"b1"}`))
		}
	}))
	defer ts.Close()
	cl, ctx := NewWithHTTP(ts.Client()), context.Background()
	if got, err := cl.GetChecks(ctx, ts.URL, "t", "g/p", scm.Change{IID: 7, Head: "h"}); err != nil || len(got.Jobs) != 1 || got.Jobs[0].ID != "9" {
		t.Errorf("%+v %v", got, err)
	}
	if got, err := cl.PipelineVersion(ctx, ts.URL, "t", "g/p", "h"); err != nil || got != ".gitlab-ci.yml=b1 .gitlab/ci=t9" {
		t.Errorf("%q %v", got, err)
	}
}

func TestLogEDefinicaoNoGitLab(t *testing.T) {
	ctx := context.Background()
	cl, url, _ := reviewServer(t, map[string]string{
		"GET /jobs/9/trace": "linha 1\nlinha 2", "GET ": `{"ci_config_path":"infra/ci.yml"}`, "GET /repository/files/infra/ci.yml": `{"blob_id":"b1"}`,
	})
	if got, err := cl.JobLog(ctx, url, "t", "g/p", "9", 7); err != nil || string(got) != "linha 2" {
		t.Errorf("log: %q %v", got, err)
	}
	if got, err := cl.PipelineVersion(ctx, url, "t", "g/p", "h"); err != nil || got != "infra/ci.yml=b1" {
		t.Errorf("definição: %q %v", got, err)
	}
	other, url, _ := reviewServer(t, map[string]string{"GET ": `{"ci_config_path":"ci.yml@outro/projeto"}`})
	if got, err := other.PipelineVersion(ctx, url, "t", "g/p", "h"); err != nil || got != ".gitlab-ci.yml=" {
		t.Errorf("de outro projeto: %q %v", got, err)
	}
	if _, err := other.PipelineVersion(ctx, "http://127.0.0.1:1", "t", "g/p", "h"); err == nil {
		t.Error("servidor fora do ar")
	}
	for _, broken := range []string{"/files/", "/tree"} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, broken) {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{}`))
		}))
		if _, err := NewWithHTTP(ts.Client()).PipelineVersion(ctx, ts.URL, "t", "g/p", "h"); err == nil {
			t.Errorf("%s com erro", broken)
		}
		ts.Close()
	}
}

func TestEventoDoCINoGitLab(t *testing.T) {
	const pipeline = `{"object_kind":"pipeline","project":{"path_with_namespace":"g/p"},"object_attributes":{"ref":%q,"status":%q}%s}`
	for name, c := range map[string]struct{ body, branch string }{
		"de branch": {fmt.Sprintf(pipeline, "b", "failed", ""), "b"},
		"de MR":     {fmt.Sprintf(pipeline, "refs/merge-requests/7/head", "success", `,"merge_request":{"iid":7,"source_branch":"b"}`), "b"},
		"rodando":   {fmt.Sprintf(pipeline, "b", "running", ""), ""},
	} {
		ev, err := parseHook(nil, []byte(c.body))
		check, ok := ev.(*scm.CheckEvent)
		if err != nil || ok != (c.branch != "") || ok && *check != (scm.CheckEvent{Project: "g/p", Branch: c.branch}) {
			t.Errorf("%s: %+v %v", name, ev, err)
		}
	}
}

// O token do OAuth não vale em PRIVATE-TOKEN, também no log, que não passa pelo mesmo caminho.
func TestLogComOTokenDoOAuth(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer t" || r.Header.Get("PRIVATE-TOKEN") != "" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer ts.Close()
	if _, err := NewWithHTTP(ts.Client()).JobLog(context.Background(), ts.URL, "t", "g/p", "9", 7); err != nil {
		t.Error(err)
	}
}
