package recordings

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// knowing é a procura destes valores.
func knowing(values ...string) *index {
	var l library
	k := l.open("ana")
	if err := l.learn(k, values); err != nil {
		panic(err)
	}
	return k.index.Load()
}

// clean passa os pedaços pela tela e pelos segredos, um por segundo, e devolve o que se
// gravaria.
func clean(values []string, pieces ...string) string { return cleanAt(80, values, pieces...) }

// cleanAt é clean numa tela com esta largura.
func cleanAt(width int, values []string, pieces ...string) string {
	var out strings.Builder
	r := newRedactor(func(t token) {
		if t.kind == letter || t.kind == space {
			out.WriteRune(t.r)
			return
		}
		out.WriteString(t.text)
	})
	r.use(knowing(values...))
	r.line.width = width
	p := newParser(r.write)
	for i, piece := range pieces {
		p.write([]byte(piece), time.Duration(i)*time.Second)
	}
	r.reset()
	return out.String()
}

func TestSoPassaOQueDesenha(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"texto, cor e acentos":       {"\x1b[1;31molá, ção\x1b[0m\r\n", "\x1b[1;31molá, ção\x1b[0m\r\n"},
		"cursor e apagar":            {"\x1b[2J\x1b[10;5Hx\x1b[K\x1b[?25l\x1b[?1049h\x1b7\x1b8", "\x1b[2J\x1b[10;5Hx\x1b[K\x1b[?25l\x1b[?1049h\x1b7\x1b8"},
		"cor verdadeira":             {"\x1b[38;2;1;2;3mx\x1b[38:5:9m", "\x1b[38;2;1;2;3mx\x1b[38:5:9m"},
		"molduras":                   {"\x1b(0q\x1b(B\x0e\x0f", "\x1b(0q\x1b(B\x0e\x0f"},
		"título":                     {"a\x1b]0;x\x07b\x1b]2;y\x1b\\c", "abc"},
		"área de transferência":      {"a\x1b]52;c;cm0gLXJm\x07b", "ab"},
		"link":                       {"\x1b]8;;https://mal.example.com\x1b\\clique\x1b]8;;\x1b\\", "clique"},
		"dentro da passagem do tmux": {"a\x1bPtmux;\x1b\x1b]52;c;eA==\x07\x1b\\b", "ab"},
		"consultas":                  {"a\x1b[c\x1b[>c\x1b[6n\x1b[?6n\x1b[18t\x1b[>q\x1bZ\x05b", "ab"},
		"mouse, foco e colagem":      {"a\x1b[?1000h\x1b[?1006h\x1b[?1004h\x1b[?2004h\x1b[?25;1000hb", "ab"},
		"teclado":                    {"a\x1b[>4;2m\x1b[>1u\x1b[=1u\x1b[?1h\x1b=b", "ab"},
		"campainha e nulos":          {"a\x07\x00\x7fb", "ab"},
		"números absurdos":           {"a\x1b[99999999999Bb\x1b[10000@c", "abc"},
		"sequência enorme":           {"a\x1b[" + strings.Repeat("1;", 500) + "mb", "ab"},
		"C1 e bidirecional":          {"a\u009b31mb\u202ec\u200bd", "a31mbcd"},
		"UTF-8 quebrado":             {"a\xff\xc3(b\xe2\x82", "a(b"},
		"UTF-8 seguido de letra":     {"\xe2\x82\xc3\xa9", "é"},
		"controle no meio":           {"a\x1b[3\x18b\x1b[3\x1b[1mc", "ab\x1b[1mc"},
		"conjunto e escape perdidos": {"a\x1b(Ab\x1b#8c\x1b\x1b[1md", "abc\x1b[1md"},
		"título cortado":             {"a\x1b]0;x\x18b\x1b]0;y\x1b[1mc", "ab\x1b[1mc"},
	} {
		if got := clean(nil, c.in); got != c.want {
			t.Errorf("%s: %q, esperado %q", name, got, c.want)
		}
		// Um byte por vez dá no mesmo.
		if got := clean(nil, strings.Split(c.in, "")...); !strings.Contains(c.in, "\xff") && !strings.Contains(c.in, "\xe2\x82") && got != c.want {
			t.Errorf("%s, letra por letra: %q, esperado %q", name, got, c.want)
		}
	}
}

func TestLetraPartidaEmDoisPedacos(t *testing.T) {
	if got := clean(nil, "a\xc3", "\xa7b"); got != "açb" {
		t.Errorf("%q", got)
	}
}

const secret = "S3nha-do-Banco!"

// Cada caso falha se o filtro de segredos for tirado, ou se comparar pedaço por pedaço.
func TestApagaOsValoresConhecidos(t *testing.T) {
	b64 := base64.StdEncoding.EncodeToString([]byte(secret))
	stars := strings.Repeat("*", len(secret))
	for name, c := range map[string]struct {
		pieces []string
		want   string
	}{
		"inteiro":                 {[]string{"x " + secret + " y"}, "x " + stars + " y"},
		"em dois pedaços":         {[]string{"x S3nha-", "do-Banco! y"}, "x " + stars + " y"},
		"letra por letra":         {strings.Split(secret, ""), stars},
		"com cor no meio":         {[]string{"S3nha\x1b[31m-do-Banco!"}, "*****\x1b[31m" + strings.Repeat("*", len(secret)-5)},
		"quebrado pela tela":      {[]string{"S3nha\r\n  -do-Banco!"}, "*****\r\n  " + strings.Repeat("*", len(secret)-5)},
		"com o cursor andando":    {[]string{"S3nha\x1b[2;1H-do-Banco!"}, "*****\x1b[2;1H" + strings.Repeat("*", len(secret)-5)},
		"com um título no meio":   {[]string{"S3nha\x1b]0;x\x07-do-Banco!"}, stars},
		"começo falso antes":      {[]string{"S3S3nha-do-Banco!"}, "S3" + stars},
		"duas vezes":              {[]string{secret + secret}, stars + stars},
		"em base64":               {[]string{b64}, strings.Repeat("*", len(b64))},
		"num endereço":            {[]string{"S3nha-do-Banco%21"}, strings.Repeat("*", len(secret)+2)},
		"parecido, mas outro":     {[]string{"S3nha-do-Barco!"}, "S3nha-do-Barco!"},
		"começo dele no fim":      {[]string{"x S3nha-do"}, "x ********"},
		"começo curto no fim":     {[]string{"x S3n"}, "x S3n"},
		"valor dentro de outro":   {[]string{"chave=abcdefgh-longo"}, "chave=" + strings.Repeat("*", 14)},
		"só o de dentro":          {[]string{"abcdefgh-curto"}, "********-curto"},
		"uma linha de um maior":   {[]string{"linha comprida número dois"}, strings.Repeat("*", 5) + " ******** ****** ****"},
		"com aspas, como no JSON": {[]string{`{"a":"diz \"oi\" aqui"}`}, `{"a":"*** ****** ****"}`},
	} {
		got := clean([]string{secret, "abcdefgh", "abcdefgh-longo", "curta\nlinha comprida número dois\nfim", `diz "oi" aqui`}, c.pieces...)
		if got != c.want {
			t.Errorf("%s: %q, esperado %q", name, got, c.want)
		}
	}
}

func TestApagaTokensEAtribuicoes(t *testing.T) {
	// Em pedaços, para o verificador de segredos do repositório não os tomar por verdadeiros.
	const begin = "-----BEGIN RSA "
	for name, c := range map[string]struct{ in, want string }{
		"token":                      {"use gh" + "p_abcDEF123, ok", "use ghp_*********, ok"},
		"token em dois formatos":     {"'glp" + "at-a_b-c'", "'glpat-*****'"},
		"não é o começo da palavra":  {"task-ant-x xghp_abc", "task-ant-x xghp_abc"},
		"variável secreta":           {"DB_PASSWORD=x!y z", "DB_PASSWORD=*** z"},
		"exportada":                  {"export API_KEY='abc'\r\nls", "export API_KEY=*****\r\n**"},
		"variável comum":             {"NODE_ENV=production", "NODE_ENV=production"},
		"tokens no texto":            {"1.2k tokens = 3", "1.2k tokens = 3"},
		"chave privada":              {begin + "PRIVATE KEY-----\r\nabc\r\ndef\r\n-----END", begin + "PRIVATE KEY-----\r\n***\r\n***\r\n-----END"},
		"token quebrado em palavras": {"gh" + "p_abc def", "ghp_*** def"},
	} {
		if got := clean(nil, c.in); got != c.want {
			t.Errorf("%s: %q, esperado %q", name, got, c.want)
		}
	}
	long := begin + "PRIVATE KEY-----" + strings.Repeat("a", maxKeyLetters+10)
	if got := clean(nil, long); !strings.HasSuffix(got, "*aaaaaaaaaa") {
		t.Errorf("a chave sem fim apagaria o resto da gravação: %q", got[len(got)-20:])
	}
}

// longToken é um token de formato conhecido com 163 letras, montado aqui para o verificador de
// segredos do repositório não o tomar por verdadeiro.
func longToken() string {
	out := []byte("ey" + "J")
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	for i := range 160 {
		out = append(out, letters[i*7%len(letters)])
	}
	return string(out)
}

// O que o tmux 3.3a da imagem das sandboxes mandou de verdade, numa tela de 80 colunas, ao
// mostrar um token de 163 letras.
func TestTokenQuebradoPeloTmux(t *testing.T) {
	k := longToken()
	for name, screen := range map[string]string{
		"a quebra do terminal não manda nada": "cat /tmp/t\r\n\x1b[?2004l" + k + "\r\n$ \x1b[?2004h",
		"no meio da linha":                    "cat /tmp/t\r\ntoken: \x1b[?2004l" + k + "\r\n$ \x1b[?2004h",
		"a do programa vira cursor":           "cat /tmp/hard\r\n\x1b[?2004l" + k[:80] + "\x1b[11;1H" + k[80:] + "\r\n$ \x1b[?2004h",
		"no pé da tela":                       "\r\n\x1b[23;3Hcat /tmp/t\r\n\x1b[K\x1b[?2004l\x1b[3S\x1b[3A" + k + "\x1b[K\r\n\x1b[K$ \x1b[?2004h",
		"no pé, letra por letra": "; echo\r\n" + k[:1] + "\x1b[K\x1b[?2004l" + k[1:80] + "\x1b[24;1H\n" + k[80:81] + "\x1b[K" + k[81:160] +
			"\x1b[24;1H\n" + k[160:161] + "\x1b[K" + k[161:] + "\r\n$ \x1b[K\x1b[?2004h",
		"o redesenho de quem se conecta": "\x1b[H16\x1b[K\r\n$ cat /tmp/t\x1b[K\r\n" + k + "\x1b[K\r\n$ while read\x1b[K",
	} {
		got := clean(nil, screen)
		if letters := strings.Count(got, "*"); letters != len(k)-3 {
			t.Errorf("%s: apagou %d letras de %d: %q", name, letters, len(k)-3, got)
		}
		if !strings.Contains(got, "$ ") {
			t.Errorf("%s: o que vem depois sumiu: %q", name, got)
		}
	}
}

func TestTokenEmVariasLinhas(t *testing.T) {
	gl, pw := "glp"+"at-", "DB_PASS"+"WORD="
	for name, c := range map[string]struct {
		width    int
		in, want string
	}{
		"token":                       {80, gl + "abcdef\r\nghijklmnop ok", gl + "******\r\n********** ok"},
		"atribuição":                  {80, pw + "01234567\r\n89abcdef ok", pw + "********\r\n******** ok"},
		"com recuo":                   {80, gl + "abcdef\r\n    ghijkl ok", gl + "******\r\n    ****** ok"},
		"em três":                     {80, "x " + gl + "ab\r\nabcdefgh\r\nabcd\r\nlista", "x " + gl + "**\r\n********\r\n****\r\nlista"},
		"uma lista embaixo":           {80, gl + "abcdef\r\nsrc\r\nREADME\r\n", gl + "******\r\n***\r\nREADME\r\n"},
		"a linha de baixo é outra":    {80, gl + "abcdef\r\n$ ls", gl + "******\r\n$ ls"},
		"a margem, com outro símbolo": {14, pw + "ab\r\n!cd ef", pw + "**\r\n*** ef"},
		"sem a margem, outro símbolo": {80, pw + "ab\r\n!cd ef", pw + "**\r\n!cd ef"},
		"o nome quebrado na margem":   {7, "DB_PASS\x1b[2;1HWORD=abc d", "DB_PASS\x1b[2;1HWORD=*** d"},
		"o nome, sem ser na margem":   {80, "DB_PASS\r\nWORD=abc d", "DB_PASS\r\nWORD=abc d"},
		"apagar a linha não é quebra": {80, gl + "a\x1b[Kb\x1b[Jc\x1b[?25ld\r\nab", gl + "*\x1b[K*\x1b[J*\x1b[?25l*\r\n**"},
		"margens seguidas":            {8, gl + "ab\x1b[2;1Habcdefgh\x1b[3;1Habcdefgh\x1b[4;1Hab\r\nls", gl + "**\x1b[2;1H********\x1b[3;1H********\x1b[4;1H**\r\nls"},
	} {
		if got := cleanAt(c.width, nil, c.in); got != c.want {
			t.Errorf("%s: %q, esperado %q", name, got, c.want)
		}
	}
}

func TestColunaDoCursor(t *testing.T) {
	l := line{width: 80}
	for _, c := range []struct {
		text string
		want int
	}{{"\x1b[5;11H", 10}, {"\n", 10}, {"\x1b[3C", 13}, {"\x1b[C", 14}, {"\x1b[7G", 6}, {"\r", 0}, {"\x1b[H", 0}, {"\x1b[3;9f", 8}, {"\x1bM", 0}} {
		if l.follow(token{kind: move, text: c.text}); l.col != c.want {
			t.Errorf("%q: %d, esperado %d", c.text, l.col, c.want)
		}
	}
	l.space('\t')
	if l.space('\t'); l.col != 16 {
		t.Errorf("tabulação: %d", l.col)
	}
	l.follow(token{kind: resize, text: "16x10"})
	for range 16 {
		l.letter()
	}
	if !l.full() {
		t.Error("a margem depois de mudar o tamanho")
	}
	if l.space(' '); l.col != 1 {
		t.Errorf("espaço depois da margem: %d", l.col)
	}
}

// O valor que chega à sandbox no meio da gravação vale também para o que já esperava.
func TestAprendeNoMeio(t *testing.T) {
	var out strings.Builder
	r := newRedactor(func(t token) { out.WriteRune(t.r) })
	r.use(knowing("segredo-antigo"))
	p := newParser(r.write)
	p.write([]byte("a segredo-"), 0)
	r.use(knowing("segredo-antigo", "segredo-novo"))
	p.write([]byte("novo segredo-antigo"), 0)
	r.reset()
	if got, want := out.String(), "a "+strings.Repeat("*", 12)+" "+strings.Repeat("*", 14); got != want {
		t.Errorf("%q, esperado %q", got, want)
	}
}

// A sandbox hostil não faz a memória crescer: o que espera por um valor tem limite.
func TestEsperaTemLimite(t *testing.T) {
	sent := 0
	r := newRedactor(func(token) { sent++ })
	r.use(knowing(secret))
	p := newParser(r.write)
	p.write([]byte("S3nha"), 0)
	for range maxBetween * 3 {
		p.write([]byte("\r"), 0)
	}
	if len(r.queue) > maxBetween+10 || sent < maxBetween {
		t.Errorf("%d à espera, %d soltos", len(r.queue), sent)
	}
	p.write([]byte("\x1b["+strings.Repeat("1", 10_000)), 0)
	if len(p.seq) > maxSequence+1 {
		t.Errorf("a sequência sem fim guarda %d bytes", len(p.seq))
	}
}

func TestValoresGrandesECurtos(t *testing.T) {
	var big strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&big, "%d-", i)
	}
	stars := strings.Repeat("*", big.Len())
	if got := clean([]string{big.String(), "abc", ""}, "x"+big.String()+" abc e o resto da linha"); got != "x"+stars+" abc e o resto da linha" {
		t.Errorf("%q", got[len(got)-40:])
	}
	// Se a gravação acaba logo depois de um valor grande, ainda não se sabe se o que veio é
	// dele: some junto.
	if got := clean([]string{big.String()}, big.String()+" depois"); got != stars+" ******" {
		t.Errorf("%q", got[len(got)-40:])
	}
	// Partes: cortado no fim, sobra menos de um trecho; começado no meio, idem.
	text := big.String()
	for name, part := range map[string]string{"sem o fim": text[:200], "do meio em diante": text[100:]} {
		if got := clean([]string{text}, part+" e o resto desta linha"); strings.Count(got, "*") < len(part)-2*window {
			t.Errorf("%s: %q", name, got)
		}
	}
	// Uma linha curta de um valor de várias só se acha com as outras.
	lines := "-----BEGIN CERTIFICATE-----\n" + strings.Repeat("MIIBqzCCAVGgAwIBAgIUabcdefgh0123\n", 5) + "abc=\n"
	if got := clean([]string{lines}, strings.ReplaceAll(lines, "\n", "\r\n")+"e o resto da tela"); strings.Contains(got, "MII") || strings.Contains(got, "abc=") || !strings.HasSuffix(got, "e o resto da tela") {
		t.Errorf("%q", got)
	}
}

// events lê o asciicast como um tocador.
func events(t *testing.T, cast string) (header map[string]any, out []string) {
	t.Helper()
	for i, line := range strings.Split(strings.TrimSuffix(cast, "\n"), "\n") {
		if i == 0 {
			if err := json.Unmarshal([]byte(line), &header); err != nil {
				t.Fatalf("cabeçalho %q: %v", line, err)
			}
			continue
		}
		var e []any
		if err := json.Unmarshal([]byte(line), &e); err != nil || len(e) != 3 {
			t.Fatalf("evento %q: %v", line, err)
		}
		at, _ := json.Marshal(e[0])
		out = append(out, string(at)+" "+e[1].(string)+" "+e[2].(string))
	}
	return header, out
}

func TestFormatoDoArquivo(t *testing.T) {
	c := &caster{started: time.Unix(1700000000, 0)}
	say := func(at time.Duration, text string) {
		for _, r := range text {
			c.write(token{kind: letter, r: r, at: at})
		}
	}
	c.write(token{kind: resize, text: size(120, 40)})
	c.write(token{kind: resize, text: size(120, 40)}) // igual: nada
	say(0, "<a>&\"ç")
	say(1500*time.Millisecond, "b")
	c.write(token{kind: resize, text: size(0, 60000), at: 2 * time.Second})
	say(2*time.Second, "c")
	c.write(token{kind: style, text: "\x1b[1m", at: time.Second}) // a hora não volta
	header, got := events(t, string(c.take()))
	if header["version"] != 2.0 || header["width"] != 120.0 || header["height"] != 40.0 || header["timestamp"] != 1.7e9 || len(header) != 4 {
		t.Errorf("cabeçalho: %v", header)
	}
	want := []string{`0 o <a>&"ç`, "1.5 o b", "2 r 1x1000", "2 o c", "2 o \x1b[1m"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("eventos: %q", got)
	}
	say(3*time.Second, strings.Repeat("x", maxEvent+1))
	if _, got := events(t, "{}\n"+string(c.take())); len(got) != 2 {
		t.Errorf("o evento grande sai em %d", len(got))
	}
	// Sem o tamanho, vale o de sempre; e quem continua não repete o cabeçalho.
	bare := &caster{}
	bare.write(token{kind: letter, r: 'x'})
	if header, _ := events(t, string(bare.take())); header["width"] != 80.0 {
		t.Errorf("sem tamanho: %v", header)
	}
	again := &caster{header: true}
	again.write(token{kind: resize, text: "10x10"})
	if got := string(again.take()); got != "[0.000,\"r\",\"10x10\"]\n" {
		t.Errorf("continuação: %q", got)
	}
}

func TestCortaEmLinhas(t *testing.T) {
	for in, want := range map[string]int{"ab\ncd\nef\n": 6, "abcdefghij\nx\n": 11, "ab": 2, "abcdef\n": 7} {
		if got := lines([]byte(in), 7); got != want {
			t.Errorf("%q: %d, esperado %d", in, got, want)
		}
	}
}

func TestPedacoSoAbreNoLugarDele(t *testing.T) {
	key, place := randomKey(), chunkPlace("rec1", "ana", 0)
	data, err := pack(key, []byte("conteúdo da tela"), place)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "conteúdo") {
		t.Error("o pedaço saiu sem cifra")
	}
	if got, err := unpack(key, data, place); err != nil || string(got) != "conteúdo da tela" {
		t.Errorf("%q %v", got, err)
	}
	flipped := append([]byte{}, data...)
	flipped[len(flipped)-1] ^= 1
	for name, bad := range map[string]func() ([]byte, error){
		"outra ordem":    func() ([]byte, error) { return unpack(key, data, chunkPlace("rec1", "ana", 1)) },
		"outra gravação": func() ([]byte, error) { return unpack(key, data, chunkPlace("rec2", "ana", 0)) },
		"outra pessoa":   func() ([]byte, error) { return unpack(key, data, chunkPlace("rec1", "bia", 0)) },
		"outra chave":    func() ([]byte, error) { return unpack(randomKey(), data, place) },
		"mexido":         func() ([]byte, error) { return unpack(key, flipped, place) },
		"chave curta":    func() ([]byte, error) { return unpack(key[:5], data, place) },
	} {
		if _, err := bad(); err == nil {
			t.Errorf("%s: abriu", name)
		}
	}
	if _, err := pack(key[:5], nil, place); err == nil {
		t.Error("cifrou com uma chave curta")
	}
	raw, _ := seal(key, []byte("não é gzip"), place)
	if _, err := unpack(key, raw, place); err == nil {
		t.Error("abriu o que não é gzip")
	}
	bomb, _ := pack(key, make([]byte, maxOpened+1), place)
	if _, err := unpack(key, bomb, place); err == nil || errors.Is(err, errInjected) {
		t.Errorf("abriu um pedaço grande demais: %v", err)
	}
}

var errInjected = errors.New("falha de teste")
