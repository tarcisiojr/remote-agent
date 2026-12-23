package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"remote-agents/internal/controlplane/scm"
)

func ghRun(id, workflow int, extra string) string {
	return fmt.Sprintf(`{"id":%d,"workflow_id":%d,"event":"push","head_branch":"agent/issue-1","head_sha":"c1","head_repository":{"full_name":"Dono/API"},%s}`, id, workflow, extra)
}

func TestEstadoDoCINoGitHub(t *testing.T) {
	const failed, passed = `"status":"completed","conclusion":"failure"`, `"status":"completed","conclusion":"success"`
	jobs := `{"jobs":[{"id":90,"name":"ok","conclusion":"success"},{"id":91,"name":"test","html_url":"https://github.com/dono/api/actions/runs/1/job/91","conclusion":"failure","steps":[{"name":"Set up job","conclusion":"success"},{"name":"go test","conclusion":"failure"}]}]}`
	infra := `{"jobs":[{"id":92,"name":"test","conclusion":"failure","steps":[{"name":"Set up job","conclusion":"failure"}]},{"id":93,"name":"sem passos","conclusion":"failure"}]}`
	change := scm.Change{IID: 1, Head: "c1", SourceBranch: "agent/issue-1"}
	for name, c := range map[string]struct {
		runs []string
		jobs string
		want string
		ids  string
	}{
		"sem execuções":         {nil, "", scm.ChecksNone, ""},
		"uma ainda roda":        {[]string{ghRun(1, 1, failed), ghRun(2, 2, `"status":"in_progress"`)}, jobs, scm.ChecksRunning, ""},
		"passou":                {[]string{ghRun(1, 1, passed)}, "", scm.ChecksPassed, ""},
		"falhou":                {[]string{ghRun(1, 1, failed), ghRun(3, 2, passed)}, jobs, scm.ChecksFailed, "91"},
		"a última do workflow":  {[]string{ghRun(1, 1, failed), ghRun(3, 1, passed)}, jobs, scm.ChecksPassed, ""},
		"cancelada":             {[]string{ghRun(1, 1, `"status":"completed","conclusion":"cancelled"`)}, "", scm.ChecksAborted, ""},
		"tempo esgotado":        {[]string{ghRun(1, 1, `"status":"completed","conclusion":"timed_out"`)}, "", scm.ChecksAborted, ""},
		"a máquina não subiu":   {[]string{ghRun(1, 1, failed)}, infra, scm.ChecksAborted, ""},
		"cancelada e uma falha": {[]string{ghRun(1, 1, failed), ghRun(3, 2, `"status":"completed","conclusion":"cancelled"`)}, jobs, scm.ChecksFailed, "91"},
		"de outro commit":       {[]string{strings.Replace(ghRun(1, 1, failed), `"c1"`, `"c0"`, 1)}, jobs, scm.ChecksNone, ""},
		"de outro branch":       {[]string{strings.Replace(ghRun(1, 1, failed), "agent/issue-1", "main", 1)}, jobs, scm.ChecksNone, ""},
		"de um fork":            {[]string{strings.Replace(ghRun(1, 1, failed), "Dono/API", "outro/api", 1)}, jobs, scm.ChecksNone, ""},
	} {
		cl, url, _ := reviewServer(t, map[string]string{
			"GET /actions/runs": `{"workflow_runs":[` + strings.Join(c.runs, ",") + `]}`, "GET /actions/runs/1/jobs": c.jobs,
		})
		got, err := cl.GetChecks(context.Background(), url, "t", "dono/api", change)
		ids := []string{}
		for _, j := range got.Jobs {
			ids = append(ids, j.ID)
		}
		if err != nil || got.State != c.want || strings.Join(ids, " ") != c.ids || (got.State == scm.ChecksAborted) != (got.Reason != "") {
			t.Errorf("%s: %+v %v", name, got, err)
		}
		if c.want == scm.ChecksFailed && (got.Jobs[0].Step != "go test" || got.Jobs[0].Name != "test" || !strings.HasSuffix(got.Jobs[0].URL, "/job/91")) {
			t.Errorf("%s: %+v", name, got.Jobs[0])
		}
	}
	cl, url, _ := reviewServer(t, map[string]string{"GET /actions/runs": `{"workflow_runs":[` + ghRun(1, 1, failed) + `]}`})
	if _, err := cl.GetChecks(context.Background(), url, "t", "dono/api", change); err == nil {
		t.Error("sem os jobs, não se sabe de quem é a falha")
	}
	cl, url, _ = reviewServer(t, nil)
	for _, project := range []string{"dono/api", "invalido"} {
		if _, err := cl.GetChecks(context.Background(), url, "t", project, change); err == nil {
			t.Errorf("%s deveria falhar", project)
		}
	}
}

func TestPaginasDoCINoGitHub(t *testing.T) {
	fill := func(n int, item string) string { return strings.TrimSuffix(strings.Repeat(item+",", n), ",") }
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first := r.URL.Query().Get("page") == "1"
		switch {
		case strings.HasSuffix(r.URL.Path, "/jobs") && first:
			_, _ = fmt.Fprintf(w, `{"jobs":[%s]}`, fill(100, `{"id":1,"conclusion":"success"}`))
		case strings.HasSuffix(r.URL.Path, "/jobs"):
			_, _ = w.Write([]byte(`{"jobs":[{"id":2,"conclusion":"failure","steps":[{"name":"x","conclusion":"failure"}]}]}`))
		case first:
			_, _ = fmt.Fprintf(w, `{"workflow_runs":[%s]}`, fill(100, ghRun(1, 1, `"status":"completed","conclusion":"success"`)))
		default:
			_, _ = fmt.Fprintf(w, `{"workflow_runs":[%s]}`, ghRun(5, 2, `"status":"completed","conclusion":"failure"`))
		}
	}))
	defer ts.Close()
	got, err := NewWithHTTP(ts.Client()).GetChecks(context.Background(), ts.URL, "t", "dono/api", scm.Change{Head: "c1", SourceBranch: "agent/issue-1"})
	if err != nil || got.State != scm.ChecksFailed || len(got.Jobs) != 1 || got.Jobs[0].ID != "2" {
		t.Errorf("%+v %v", got, err)
	}
}

func TestLogEDefinicaoNoGitHub(t *testing.T) {
	ctx := context.Background()
	cl, url, calls := reviewServer(t, map[string]string{
		"GET /actions/jobs/91/logs": "linha 1\nlinha 2",
		"GET /contents/.github":     `[{"name":"workflows","sha":"w1"},{"name":"CODEOWNERS","sha":"x"},{"name":"actions","sha":"a1"}]`,
	})
	if got, err := cl.JobLog(ctx, url, "t", "dono/api", "91", 7); err != nil || string(got) != "linha 2" {
		t.Errorf("log: %q %v (%v)", got, err, *calls)
	}
	if got, err := cl.PipelineVersion(ctx, url, "t", "dono/api", "c1"); err != nil || got != "workflows=w1 actions=a1" {
		t.Errorf("definição: %q %v", got, err)
	}
	empty, url, _ := reviewServer(t, nil)
	if got, err := empty.PipelineVersion(ctx, url, "t", "dono/api", "c1"); err != nil || got != "" {
		t.Errorf("sem a pasta: %q %v", got, err)
	}
	if _, err := empty.JobLog(ctx, url, "t", "dono/api", "91", 7); scm.StatusOf(err) != http.StatusNotFound {
		t.Errorf("log apagado: %v", err)
	}
	if _, err := empty.JobLog(ctx, url, "t", "invalido", "91", 7); err == nil {
		t.Error("projeto inválido no log")
	}
	if _, err := empty.PipelineVersion(ctx, url, "t", "invalido", "c1"); err == nil {
		t.Error("projeto inválido na definição")
	}
	if _, err := empty.PipelineVersion(ctx, "http://127.0.0.1:1", "t", "dono/api", "c1"); err == nil {
		t.Error("servidor fora do ar")
	}
}

func TestEventoDoCINoGitHub(t *testing.T) {
	const run = `{"action":"%s","repository":{"full_name":"dono/api"},"workflow_run":{"head_branch":"b","head_repository":{"full_name":"%s"}}}`
	for name, c := range map[string]struct {
		body string
		want bool
	}{
		"terminou": {fmt.Sprintf(run, "completed", "Dono/api"), true}, "começou": {fmt.Sprintf(run, "requested", "dono/api"), false}, "fork": {fmt.Sprintf(run, "completed", "outro/api"), false},
	} {
		ev, err := parseHook(http.Header{"X-Github-Event": {"workflow_run"}}, []byte(c.body))
		check, ok := ev.(*scm.CheckEvent)
		if err != nil || ok != c.want || ok && *check != (scm.CheckEvent{Project: "dono/api", Branch: "b"}) {
			t.Errorf("%s: %+v %v", name, ev, err)
		}
	}
}
