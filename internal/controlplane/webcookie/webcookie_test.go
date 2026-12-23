package webcookie

import "testing"

func TestNomeDosCookies(t *testing.T) {
	if got := Name(Session, true) + " " + Name(Session, false); got != "__Host-ra_session ra_session" {
		t.Error(got)
	}
	for name, want := range map[string]bool{
		"ra_session": true, "__Host-ra_session": true, "__host-ra_oauth": true, "ra_preview": true, "ra_login_step": true,
		"sessao": false, "__Host-sessao": false, "__Host-": false, "": false, "ra_sessionx": false,
	} {
		if Platform(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
}
