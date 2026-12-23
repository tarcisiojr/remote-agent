package browser

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// freeMemory diz quanta memória a sandbox ainda pode usar, pelo limite do cgroup dela
// ou, sem limite, pelo que a máquina tem. ok é falso se não der para saber.
func freeMemory(root string) (free int64, ok bool) {
	for _, c := range []struct{ limit, used, stat, cache string }{
		{"sys/fs/cgroup/memory.max", "sys/fs/cgroup/memory.current", "sys/fs/cgroup/memory.stat", "inactive_file"},
		{"sys/fs/cgroup/memory/memory.limit_in_bytes", "sys/fs/cgroup/memory/memory.usage_in_bytes", "sys/fs/cgroup/memory/memory.stat", "total_inactive_file"},
	} {
		limit, hasLimit := readNumber(filepath.Join(root, c.limit))
		used, hasUsed := readNumber(filepath.Join(root, c.used))
		// O cgroup v1 escreve um número enorme quando não há limite.
		if !hasLimit || !hasUsed || limit > 1<<50 {
			continue
		}
		// O cache de arquivos que ninguém usa é devolvido antes de faltar memória.
		cache, _ := field(filepath.Join(root, c.stat), c.cache)
		return limit - used + cache, true
	}
	kb, ok := field(filepath.Join(root, "proc/meminfo"), "MemAvailable:")
	return kb << 10, ok
}

func readNumber(path string) (int64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	return n, err == nil
}

// field lê o número ao lado de name, num arquivo com um campo por linha.
func field(path, name string) (int64, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	for line := range strings.Lines(string(data)) {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == name {
			n, err := strconv.ParseInt(f[1], 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}
