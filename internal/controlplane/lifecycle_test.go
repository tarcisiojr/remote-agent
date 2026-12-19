package controlplane

import (
	"errors"
	"testing"
)

func TestTransicoesValidas(t *testing.T) {
	tests := []struct {
		from SandboxState
		ev   Event
		want SandboxState
	}{
		{StateProvisioning, EventSucceeded, StateRunning},
		{StateProvisioning, EventFailed, StateFailed},
		{StateRunning, EventSuspend, StateSuspending},
		{StateSuspending, EventSucceeded, StateSuspended},
		{StateSuspended, EventResume, StateResuming},
		{StateResuming, EventSucceeded, StateRunning},
		{StateRunning, EventDelete, StateDeleting},
		{StateSuspended, EventDelete, StateDeleting},
		{StateFailed, EventDelete, StateDeleting},
		{StateFailed, EventResume, StateResuming},
		{StateDeleting, EventFailed, StateFailed},
	}
	for _, tt := range tests {
		got, err := Transition(tt.from, tt.ev)
		if err != nil || got != tt.want {
			t.Errorf("%s + %s = %s, %v; esperado %s", tt.from, tt.ev, got, err, tt.want)
		}
	}
}

func TestTransicoesInvalidas(t *testing.T) {
	invalid := []struct {
		from SandboxState
		ev   Event
	}{
		{StateRunning, EventResume},
		{StateSuspended, EventSuspend},
		{StateProvisioning, EventDelete},
		{StateDeleting, EventDelete},
		{"desconhecido", EventSucceeded},
	}
	for _, tt := range invalid {
		if _, err := Transition(tt.from, tt.ev); !errors.Is(err, ErrInvalidTransition) {
			t.Errorf("%s + %s deveria falhar, veio %v", tt.from, tt.ev, err)
		}
	}
}

func TestBusy(t *testing.T) {
	for _, s := range []SandboxState{StateProvisioning, StateSuspending, StateResuming, StateDeleting} {
		if !s.Busy() {
			t.Errorf("%s deveria estar ocupado", s)
		}
	}
	for _, s := range []SandboxState{StateRunning, StateSuspended, StateFailed} {
		if s.Busy() {
			t.Errorf("%s não deveria estar ocupado", s)
		}
	}
	if !(User{Role: RoleAdmin}).IsAdmin() || (User{Role: RoleDev}).IsAdmin() {
		t.Error("IsAdmin incorreto")
	}
}
