package cptest

import (
	"context"
	"sync"

	"remote-agents/internal/controlplane/scm"
)

// FakeChecks é o CI de um servidor de código, que responde o que o teste mandar.
type FakeChecks struct {
	mu       sync.Mutex
	checks   scm.Checks
	logs     map[string]string
	pipeline map[string]string // por commit; o que falta é igual em todos
	errs     map[string]error
}

// SetChecks troca o estado do CI.
func (f *FakeChecks) SetChecks(c scm.Checks) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks = c
}

// SetLog troca o log de um job.
func (f *FakeChecks) SetLog(job, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.logs == nil {
		f.logs = map[string]string{}
	}
	f.logs[job] = text
}

// SetPipeline troca a definição do pipeline num commit.
func (f *FakeChecks) SetPipeline(commit, version string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pipeline == nil {
		f.pipeline = map[string]string{}
	}
	f.pipeline[commit] = version
}

// FailChecks faz um método falhar; nil o conserta.
func (f *FakeChecks) FailChecks(method string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.errs == nil {
		f.errs = map[string]error{}
	}
	f.errs[method] = err
}

func (f *FakeChecks) checkErr(method string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.errs[method]
}

// GetChecks devolve o estado que SetChecks deu.
func (f *FakeChecks) GetChecks(context.Context, string, string, string, scm.Change) (scm.Checks, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checks, f.errs["GetChecks"]
}

// JobLog devolve o log que SetLog deu.
func (f *FakeChecks) JobLog(_ context.Context, _, _, _, job string, limit int) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	log := f.logs[job]
	return []byte(log[max(0, len(log)-limit):]), f.errs["JobLog"]
}

// PipelineVersion devolve a definição que SetPipeline deu ao commit.
func (f *FakeChecks) PipelineVersion(_ context.Context, _, _, _, commit string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pipeline[commit], f.errs["PipelineVersion"]
}
