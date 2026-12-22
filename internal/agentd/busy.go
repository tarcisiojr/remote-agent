package agentd

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A tela não basta para saber se o agente trabalha: uma compilação ou uma
// bateria de testes pode passar uma hora sem escrever nada. Este arquivo olha os
// processos da sessão, o que vale para qualquer agente.
const (
	// commandAge separa o que o agente abre ao começar (servidores MCP, por
	// exemplo) dos comandos que ele roda depois. É curto porque uma tarefa pede o
	// primeiro comando logo: tomar um servidor lento por comando deixa a sandbox
	// ligada por até commandMax, e o contrário interromperia o trabalho.
	commandAge = 5 * time.Second
	// commandMax é até quando um processo parado conta como comando. Passado
	// isso, só conta se gastar CPU: um servidor de desenvolvimento esquecido não
	// segura a sandbox para sempre.
	commandMax = 2 * time.Hour
	// Quanto de um núcleo mostra trabalho: num comando e na sessão toda, em que
	// entra a animação da tela do próprio agente.
	commandCPU = 0.05
	sessionCPU = 0.20
	// sampleEvery é o menor intervalo em que o uso de CPU diz algo.
	sampleEvery = 5 * time.Second
	// clockTicks é o USER_HZ do Linux, 100 em toda arquitetura que se usa.
	clockTicks = 100
)

// process é um processo como o /proc o descreve.
type process struct {
	parent int
	cpu    time.Duration // gasta desde o início
	start  time.Duration // desde que a máquina ligou
}

// busyMeter diz quais sessões têm um comando rodando.
type busyMeter struct {
	// root é o /proc; outro diretório nos testes.
	root string

	mu   sync.Mutex
	at   time.Duration // da última amostra, desde que a máquina ligou
	last map[int]process
	rate map[int]float64 // fração de um núcleo entre as duas últimas amostras
	seen map[string]time.Time
}

// busy informa, para o processo raiz de cada sessão, se ela está ocupada. Sem
// /proc (fora do Linux), nenhuma está, e vale só a atividade da tela.
func (b *busyMeter) busy(roots map[string]int) map[string]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now, procs := b.read()
	if procs == nil {
		return nil
	}
	b.sample(now, procs)
	children := map[int][]int{}
	for pid, p := range procs {
		children[p.parent] = append(children[p.parent], pid)
	}
	out := make(map[string]bool, len(roots))
	for name, root := range roots {
		if top, ok := procs[root]; ok {
			out[name] = b.working(now, root, top.start, procs, children)
		}
	}
	return out
}

// working percorre os processos da sessão.
func (b *busyMeter) working(now time.Duration, root int, began time.Duration, procs map[int]process, children map[int][]int) bool {
	total := b.rate[root]
	queue := append([]int(nil), children[root]...)
	visited := map[int]bool{root: true}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if visited[pid] {
			continue
		}
		visited[pid] = true
		p := procs[pid]
		if p.start-began > commandAge && (now-p.start < commandMax || b.rate[pid] >= commandCPU) {
			return true
		}
		total += b.rate[pid]
		queue = append(queue, children[pid]...)
	}
	return total >= sessionCPU
}

// sample mede o uso de CPU desde a amostra anterior.
func (b *busyMeter) sample(now time.Duration, procs map[int]process) {
	elapsed := now - b.at
	if b.last != nil && elapsed < sampleEvery {
		return
	}
	rate := make(map[int]float64, len(procs))
	for pid, p := range procs {
		if before, ok := b.last[pid]; ok && before.start == p.start { // o mesmo, e não um pid reusado
			rate[pid] = float64(p.cpu-before.cpu) / float64(elapsed)
		}
	}
	b.at, b.last, b.rate = now, procs, rate
}

// read lê o tempo ligado e os processos; nil se não houver /proc.
func (b *busyMeter) read() (time.Duration, map[int]process) {
	raw, err := os.ReadFile(filepath.Join(b.root, "uptime"))
	if err != nil {
		return 0, nil
	}
	first, _, _ := strings.Cut(string(raw), " ")
	uptime, err := strconv.ParseFloat(strings.TrimSpace(first), 64)
	if err != nil {
		return 0, nil
	}
	entries, err := os.ReadDir(b.root)
	if err != nil {
		return 0, nil
	}
	procs := map[int]process{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile(filepath.Join(b.root, e.Name(), "stat"))
		if err != nil {
			continue // acabou de sair
		}
		if p, ok := parseStat(string(stat)); ok {
			procs[pid] = p
		}
	}
	return time.Duration(uptime * float64(time.Second)), procs
}

// parseStat lê uma linha de /proc/<pid>/stat. O nome do programa vem entre
// parênteses e pode ter espaços e parênteses: os campos começam depois do último.
func parseStat(line string) (process, bool) {
	i := strings.LastIndexByte(line, ')')
	if i < 0 {
		return process{}, false
	}
	f := strings.Fields(line[i+1:])
	if len(f) < 20 || f[0] == "Z" { // um zumbi já terminou
		return process{}, false
	}
	parent, errP := strconv.Atoi(f[1])
	user, errU := strconv.ParseInt(f[11], 10, 64)
	system, errS := strconv.ParseInt(f[12], 10, 64)
	start, errT := strconv.ParseInt(f[19], 10, 64)
	if errP != nil || errU != nil || errS != nil || errT != nil {
		return process{}, false
	}
	const tick = time.Second / clockTicks
	return process{parent: parent, cpu: time.Duration(user+system) * tick, start: time.Duration(start) * tick}, true
}

// until lembra quando cada sessão foi vista ocupada, para o tempo sem uso contar
// do fim do comando, e não da última linha que ele escreveu.
func (b *busyMeter) until(busy map[string]bool, now time.Time) map[string]time.Time {
	b.mu.Lock()
	defer b.mu.Unlock()
	seen := make(map[string]time.Time, len(busy))
	for name, working := range busy {
		if working {
			seen[name] = now
		} else if at, ok := b.seen[name]; ok {
			seen[name] = at
		}
	}
	b.seen = seen
	return seen
}
