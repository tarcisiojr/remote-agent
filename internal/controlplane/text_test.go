package controlplane_test

import (
	"testing"

	cp "remote-agents/internal/controlplane"
)

func TestRepoKey(t *testing.T) {
	for in, want := range map[string]string{
		"https://GitLab.com/Grupo/API.git": "gitlab.com/grupo/api",
		"https://gitlab.com/grupo/api/":    "gitlab.com/grupo/api",
		"https://gitlab.com/":              "",
		"":                                 "",
		"grupo/api":                        "",
	} {
		if got := cp.RepoKey(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
