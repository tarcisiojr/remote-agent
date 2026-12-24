package recordings

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
	"remote-agents/internal/controlplane/secrets"
)

// pem é um valor de 8 KB em linhas de 64 letras, como um certificado.
func pem(seed int) string {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	r := rand.New(rand.NewPCG(1, uint64(seed)))
	var out strings.Builder
	for out.Len() < secrets.MaxValueSize-65 {
		for range 64 {
			out.WriteByte(letters[r.IntN(len(letters))])
		}
		out.WriteByte('\n')
	}
	return out.String()
}

// symbols é um valor que cresce em toda forma em que se escreve.
func symbols(seed int) string {
	r := rand.New(rand.NewPCG(2, uint64(seed)))
	out := make([]byte, secrets.MaxValueSize)
	for i := range out {
		out[i] = "<>&\"\\"[r.IntN(5)]
	}
	return string(out)
}

func heap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// O máximo que uma pessoa pode ter: 100 variáveis gerais, 50 do repositório e as de três
// times, geral e do repositório, todas com 8 KB. O control plane tem 512 Mi, para tudo.
func TestMemoriaDosValores(t *testing.T) {
	const limit = 512 << 20
	for name, value := range map[string]func(int) string{"certificados": pem, "símbolos": symbols} {
		values := make([]string, 150+3*2*cp.MaxTeamVariables)
		for i := range values {
			values[i] = value(i)
		}
		before := heap()
		var l library
		began := time.Now()
		peak := peakWhile(func() {
			if err := l.learn(l.open("ana"), values); err != nil {
				t.Fatalf("%s: o máximo de variáveis não cabe: %v", name, err)
			}
		})
		took := time.Since(began)
		// Outras gravações da mesma pessoa não somam.
		for range 20 {
			k := l.open("ana")
			if err := l.learn(k, values); err != nil {
				t.Fatal(err)
			}
			newRedactor(func(token) {}).use(k.index.Load())
		}
		kept := heap() - before
		t.Logf("%s: %d valores, %d MB guardados (peso %d MB), pico de %d MB, %s", name, len(values), kept>>20, l.weight>>20, (peak-before)>>20, took)
		if kept > limit/8 || kept > uint64(l.weight)*2 {
			t.Errorf("%s: %d MB guardados, para um peso de %d MB", name, kept>>20, l.weight>>20)
		}
		if peak-before > limit/2 {
			t.Errorf("%s: pico de %d MB ao montar", name, (peak-before)>>20)
		}
		for range 21 {
			l.close("ana")
		}
		if l.weight != 0 || len(l.people) != 0 {
			t.Errorf("%s: ficou %d de peso e %d pessoas", name, l.weight, len(l.people))
		}
	}
}

// peakWhile é o maior heap visto enquanto do roda.
func peakWhile(do func()) uint64 {
	stop, peak := make(chan struct{}), make(chan uint64)
	go func() {
		var most uint64
		var m runtime.MemStats
		for {
			runtime.ReadMemStats(&m)
			most = max(most, m.HeapAlloc)
			select {
			case <-stop:
				peak <- most
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	do()
	close(stop)
	return <-peak
}

// O teto é por pessoa e de todas. Passar dele não muda o que já se procurava.
func TestTetoDosValores(t *testing.T) {
	many := func(from, n int) []string {
		out := make([]string, n)
		for i := range out {
			// Linhas curtas: o começo de cada uma é o que mais ocupa.
			var b strings.Builder
			for j := 0; b.Len() < secrets.MaxValueSize-20; j++ {
				fmt.Fprintf(&b, "%07d%09d\n", from+i, j)
			}
			out[i] = b.String()
		}
		return out
	}
	var l library
	ana := l.open("ana")
	if err := l.learn(ana, many(0, 100)); err != nil {
		t.Fatal(err)
	}
	was, weight := ana.index.Load(), l.weight
	if err := l.learn(ana, many(100, 1000)); !errors.Is(err, errTooManySecrets) {
		t.Fatalf("passou do teto da pessoa: %v, %d MB", err, l.weight>>20)
	}
	if ana.index.Load() != was || l.weight != weight || len(ana.seen) != 100 {
		t.Error("o que não coube mudou alguma coisa")
	}
	var err error
	people := 1
	for ; err == nil && people < 20; people++ {
		err = l.learn(l.open(fmt.Sprint("pessoa-", people)), many(people*1000, 100))
	}
	if !errors.Is(err, errTooManySecrets) || l.weight > maxKnownAll || people < 3 {
		t.Errorf("o teto de todas: %v, %d MB com %d pessoas", err, l.weight>>20, people)
	}
}

// A procura compacta acha o mesmo que comparar cada valor com o texto todo.
func TestProcuraIgualACompararTudo(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 3))
	word := func(n int) string { // duas letras: os valores se repetem e se cruzam
		out := make([]byte, n)
		for i := range out {
			out[i] = "ab"[r.IntN(2)]
		}
		return string(out)
	}
	for round := range 300 {
		var values []string
		for range 1 + r.IntN(4) {
			values = append(values, word(4+r.IntN(60)))
		}
		text := ""
		for range 6 {
			text += word(r.IntN(30)) + values[r.IntN(len(values))] + "zzzzzzzzzzzzzzzz"
		}
		want := []byte(text)
		var all []string
		for _, v := range values {
			for f := range forms(v) {
				all = append(all, string(f))
			}
		}
		for i := range text {
			for _, v := range all {
				if strings.HasPrefix(text[i:], v) {
					copy(want[i:], strings.Repeat("*", len(v)))
				}
			}
		}
		got := clean(values, text)
		for i := range want {
			if want[i] == '*' && got[i] != '*' {
				t.Fatalf("rodada %d: passou uma letra em %d\nvalores %q\ntexto    %s\ngravou   %s\nesperado %s", round, i, values, text, got, want)
			}
		}
		if len(slices.DeleteFunc(slices.Clone(values), func(v string) bool { return len(v) > window })) == len(values) && got != string(want) {
			t.Fatalf("rodada %d: apagou a mais\nvalores %q\ntexto    %s\ngravou   %s\nesperado %s", round, values, text, got, want)
		}
	}
}

func BenchmarkLimpeza(b *testing.B) {
	values := make([]string, 450)
	for i := range values {
		values[i] = pem(i)
	}
	index := knowing(values...)
	data := []byte(strings.Repeat(pem(10_000)+values[7], 65)[:1<<20])
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		r := newRedactor(func(token) {})
		r.use(index)
		newParser(r.write).write(data, 0)
	}
}
