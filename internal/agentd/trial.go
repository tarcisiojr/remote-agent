package agentd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"remote-agents/internal/protocol"
)

// DefaultChecksTimeout limita os comandos do teste, somados.
const DefaultChecksTimeout = 10 * time.Minute

// maxTrialError corta o motivo da preparação: a saída vai à parte.
const maxTrialError = 4 << 10

// Trial roda os comandos com que um blueprint confere a sandbox e guarda o
// resultado. Só existe numa sandbox de teste.
type Trial struct {
	Workspace Workspace
	Checks    []string
	// SetupLog é a saída da preparação; Log, a dos comandos.
	SetupLog, Log string
	Timeout       time.Duration
	// Saved é a atualização do workspace salvo, se a sandbox testa uma.
	Saved *SavedUpdate

	mu     sync.Mutex
	result protocol.Trial
}

// ParseChecks lê AGENTD_CHECKS, que só o control plane define.
func ParseChecks(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	var checks []string
	if err := json.Unmarshal([]byte(raw), &checks); err != nil {
		return nil, fmt.Errorf("lendo os comandos do teste: %w", err)
	}
	return checks, nil
}

// Run confere a sandbox já preparada. prepared é o erro da preparação: com ele, os
// comandos nem começam.
func (t *Trial) Run(ctx context.Context, prepared error) {
	if prepared != nil {
		t.finish(ctx, protocol.Trial{Step: protocol.TrialPrepare, Error: strings.ToValidUTF8(prepared.Error()[:min(len(prepared.Error()), maxTrialError)], "")}, t.SetupLog)
		return
	}
	t.set(protocol.Trial{Step: protocol.TrialChecks})
	t.finish(ctx, t.check(ctx), t.Log)
}

// check roda os comandos na ordem; o primeiro erro encerra.
func (t *Trial) check(ctx context.Context) protocol.Trial {
	result := protocol.Trial{Step: protocol.TrialChecks}
	out, err := createLog(t.Log)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	defer out.Close()
	timeout := t.Timeout
	if timeout == 0 {
		timeout = DefaultChecksTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for _, command := range t.Checks {
		_, _ = fmt.Fprintf(out, "$ %s\n", command)
		err := runScript(ctx, t.Workspace.Dir, command, out)
		if err == nil {
			continue
		}
		result.Command, result.ExitCode, result.TimedOut = command, -1, ctx.Err() != nil
		var exit *exec.ExitError
		switch {
		case result.TimedOut:
		case errors.As(err, &exit):
			result.ExitCode = exit.ExitCode()
		default:
			result.Error = err.Error()
		}
		return result
	}
	result.Passed = true
	return result
}

func (t *Trial) finish(ctx context.Context, result protocol.Trial, log string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), gitTimeout)
	defer cancel()
	note := ""
	if t.Saved != nil && t.Saved.Done {
		note = t.Saved.Note + t.Workspace.kept(ctx)
		result.Updated, note = true, strings.ToValidUTF8(note[:min(len(note), maxTrialError)], "")
	}
	result.Done, result.Output = true, note+tail(log, int64(protocol.MaxTrialOutput-len(note)))
	if commit, err := t.Workspace.git(ctx, "rev-parse", "HEAD"); err == nil {
		result.Commit = strings.TrimSpace(string(commit))
	}
	t.set(result)
}

func (t *Trial) set(result protocol.Trial) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.result = result
}

// Answer responde só ao pedido do resultado: nada mais é lido desta sandbox.
func (t *Trial) Answer(_ context.Context, path string) (json.RawMessage, error) {
	if path != protocol.TrialPath {
		return nil, errors.New("esta é uma sandbox de teste: só informa o resultado")
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return json.Marshal(t.result)
}

func createLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("criando a pasta de %s: %w", filepath.Base(path), err)
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("criando %s: %w", filepath.Base(path), err)
	}
	return out, nil
}

// tail lê o fim de um arquivo; vazio se ele não existe.
func tail(path string, limit int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if info, err := f.Stat(); err == nil && info.Size() > limit {
		if _, err := f.Seek(-limit, io.SeekEnd); err != nil {
			return ""
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return ""
	}
	return strings.ToValidUTF8(string(data), "")
}
