package authorship

import "testing"

func TestQuiet(t *testing.T) {
	const z = zeroWidth
	for text, want := range map[string]string{
		"texto comum, a < b e a & b": "texto comum, a < b e a & b",
		"@todos":                     "@" + z + "todos",
		"![x](https://a/b.png)":      "!" + z + "[x]" + z + "(https://a/b.png)",
		"[x][r]\n[r]: https://a":     "[x]" + z + "[r]\n[r]" + z + ": https://a",
		"<img src=x>":                "<" + z + "img src=x>",
		"<!-- oculto -->":            "<" + z + "!-- oculto -->",
		"&#64;todos &commat;todos":   "&" + z + "#" + z + "64;todos &" + z + "commat;todos",
		"```suggestion\nx\n```":      "```\nx\n```",
		"> ~~~ suggestion:-0+1\nx":   "> ~~~\nx",
		"1. ```suggestion\n   x":     "1. ```\n   x",
		"> 12) - ~~~suggestion\nx":   "> 12) - ~~~\nx",
		"#123 e dono/repo#1":         "#" + z + "123 e dono/repo#" + z + "1",
		"!45, GH-6 e &7":             "!" + z + "45, GH-" + z + "6 e &" + z + "7",
		"https://a/b/issues/9":       "https://a/b/issues/" + z + "9",
		"# Título e C#":              "# Título e C#",
		"```go\nx\n```":              "```go\nx\n```",
		"a\r\nb":                     "a\nb",
	} {
		if got := Quiet(text); got != want {
			t.Errorf("Quiet(%q) = %q, esperado %q", text, got, want)
		}
	}
}
