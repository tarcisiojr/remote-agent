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
	calls    map[string]int
	hold     string
}

// CheckCalls diz quantas vezes um método foi chamado.
func (f *FakeChecks) CheckCalls(method string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[method]
}

// HoldNext prende a próxima chamada do método até o prazo dela acabar.
func (f *FakeChecks) HoldNext(method string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hold = method
}

func (f *FakeChecks) wait(ctx context.Context, method string) error {
	f.mu.Lock()
	held := f.hold == method
	if held {
		f.hold = ""
	}
	f.mu.Unlock()
	if !held {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

// call conta a chamada; quem chama tem a trava.
func (f *FakeChecks) call(method string) error {
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[method]++
	return f.errs[method]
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
func (f *FakeChecks) GetChecks(ctx context.Context, _, _, _ string, _ scm.Change) (scm.Checks, error) {
	if err := f.wait(ctx, "GetChecks"); err != nil {
		return scm.Checks{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checks, f.call("GetChecks")
}

// JobLog devolve o log que SetLog deu.
func (f *FakeChecks) JobLog(ctx context.Context, _, _, _, job string, limit int) ([]byte, error) {
	if err := f.wait(ctx, "JobLog"); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	log := f.logs[job]
	return []byte(log[max(0, len(log)-limit):]), f.call("JobLog")
}

// PipelineVersion devolve a definição que SetPipeline deu ao commit.
func (f *FakeChecks) PipelineVersion(_ context.Context, _, _, _, commit string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pipeline[commit], f.call("PipelineVersion")
}
