package agentd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// fakeProc é um /proc de mentira, com o relógio na mão do teste.
type fakeProc struct {
	t    *testing.T
	root string
}

func newFakeProc(t *testing.T) fakeProc {
	f := fakeProc{t, t.TempDir()}
	f.uptime(1000)
	return f
}

func (f fakeProc) uptime(seconds float64) {
	f.t.Helper()
	write(f.t, filepath.Join(f.root, "uptime"), fmt.Sprintf("%.2f 123.45\n", seconds))
}

// process põe um processo que começou em start e gastou cpu, em segundos.
func (f fakeProc) process(pid, parent int, state string, start, cpu float64) {
	f.t.Helper()
	dir := filepath.Join(f.root, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	write(f.t, filepath.Join(dir, "stat"), fmt.Sprintf("%d (um (nome) ruim) %s %d 1 1 0 -1 0 0 0 0 0 %d 0 0 0 20 0 1 0 %d 0 0\n", pid, state, parent, int(cpu*100), int(start*100)))
}

func TestComandoDoAgenteContaComoOcupado(t *testing.T) {
	const pane = 100
	for name, c := range map[string]struct {
		setup func(f fakeProc)
		after func(f fakeProc) // 10 segundos depois
		want  bool
	}{
		"agente à espera": {func(f fakeProc) { f.process(101, pane, "S", 1, 5) }, nil, false},
		"servidor que nasce com o agente": {func(f fakeProc) {
			f.process(101, pane, "S", 1, 5)
			f.process(102, 101, "S", 4, 1)
		}, nil, false},
		"comando pedido assim que a sessão abre": {func(f fakeProc) {
			f.process(101, pane, "S", 1, 5)
			f.process(102, 101, "S", 12, 0)
		}, nil, true},
		"compilação silenciosa": {func(f fakeProc) {
			f.process(101, pane, "S", 1, 5)
			f.process(102, 101, "S", 900, 0)
			f.process(103, 102, "S", 900, 0)
		}, nil, true},
		"comando que já terminou": {func(f fakeProc) {
			f.process(101, pane, "S", 1, 5)
			f.process(102, 101, "Z", 900, 0)
		}, nil, false},
		"de outra sessão": {func(f fakeProc) {
			f.process(200, 1, "S", 0, 0)
			f.process(201, 200, "S", 900, 0)
		}, nil, false},
		"servidor de desenvolvimento esquecido": {func(f fakeProc) {
			f.uptime(20000)
			f.process(101, pane, "S", 900, 50)
		}, func(f fakeProc) { f.uptime(20010); f.process(101, pane, "S", 900, 50.1) }, false},
		"teste de três horas gastando CPU": {func(f fakeProc) {
			f.uptime(20000)
			f.process(101, pane, "S", 900, 50)
		}, func(f fakeProc) { f.uptime(20010); f.process(101, pane, "S", 900, 55) }, true},
		"o próprio agente calculando": {func(f fakeProc) { f.process(101, pane, "S", 1, 5) },
			func(f fakeProc) { f.uptime(1010); f.process(101, pane, "S", 1, 9) }, true},
		"animação da tela": {func(f fakeProc) { f.process(101, pane, "S", 1, 5) },
			func(f fakeProc) { f.uptime(1010); f.process(101, pane, "S", 1, 5.5) }, false},
	} {
		f := newFakeProc(t)
		f.process(pane, 1, "S", 0, 0)
		c.setup(f)
		b := busyMeter{root: f.root}
		got := b.busy(map[string]int{"s1": pane})
		if c.after != nil {
			c.after(f)
			got = b.busy(map[string]int{"s1": pane})
		}
		if got["s1"] != c.want {
			t.Errorf("%s: ocupado = %v", name, got["s1"])
		}
	}
}

func TestSemProcNinguemEstaOcupado(t *testing.T) {
	empty, broken := t.TempDir(), t.TempDir()
	write(t, filepath.Join(broken, "uptime"), "agora\n")
	for _, root := range []string{empty, broken} {
		if got := (&busyMeter{root: root}).busy(map[string]int{"s1": 1}); len(got) != 0 {
			t.Errorf("%v", got)
		}
	}
	for _, line := range []string{"", "1 (x) S", "1 (x) S a 1 1 0 -1 0 0 0 0 0 1 0 0 0 20 0 1 0 5 0"} {
		if _, ok := parseStat(line); ok {
			t.Errorf("%q não é uma linha válida", line)
		}
	}
}

func TestFimDoComandoContaComoAtividade(t *testing.T) {
	ctx := context.Background()
	_, tmux := newFakeTmux() // o terminal de toda sessão é o processo 100
	f := newFakeProc(t)
	f.process(100, 1, "S", 0, 0)
	f.process(101, 100, "S", 900, 0)
	tmux.busy.root = f.root
	if _, err := tmux.Create(ctx, "s1", "", nil); err != nil {
		t.Fatal(err)
	}
	list, err := tmux.List(ctx)
	if err != nil || len(list) != 1 || !list[0].Busy || list[0].LastActivity.Unix() != 1700000100 {
		t.Fatalf("num comando: %+v %v", list, err)
	}
	if err := os.RemoveAll(filepath.Join(f.root, "101")); err != nil {
		t.Fatal(err)
	}
	list, _ = tmux.List(ctx)
	if list[0].Busy || time.Since(list[0].LastActivity) > time.Minute {
		t.Fatalf("o tempo sem uso conta do fim do comando: %+v", list[0])
	}
}
