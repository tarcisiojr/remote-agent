package storetest

import (
	"errors"
	"slices"
	"testing"
	"time"

	cp "remote-agents/internal/controlplane"
)

func testChat(t *testing.T, s cp.Store) {
	at := time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)
	ana, _ := s.UpsertUser(ctx, cp.User{Subject: "ana", Email: "ana@x.com", Name: "Ana"})
	bia, _ := s.UpsertUser(ctx, cp.User{Subject: "bia", Email: "bia@x.com", Name: "Bia"})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := func(err, target error) {
		t.Helper()
		if !errors.Is(err, target) {
			t.Errorf("%v, esperava %v", err, target)
		}
	}

	// O canal: configurar de novo não esquece como ele vai.
	want(s.PutChatCode(ctx, ana.ID, "slack", "h", at), cp.ErrNotFound)
	must(s.PutChatChannel(ctx, cp.ChatChannel{Service: "slack", Account: "T1", Name: "Acme", UpdatedAt: at}))
	must(s.PutChatChannel(ctx, cp.ChatChannel{Service: "google-chat", Enabled: true, Account: "robo", Name: "robo", UpdatedAt: at}))
	must(s.NoteChatChannel(ctx, "slack", true, false, "", at))
	must(s.NoteChatChannel(ctx, "slack", false, true, "", at.Add(time.Second)))
	must(s.NoteChatChannel(ctx, "slack", false, false, "recusou", at.Add(2*time.Second)))
	must(s.NoteChatChannel(ctx, "slack", true, false, "", at.Add(3*time.Second)))
	must(s.NoteChatChannel(ctx, "outro", true, false, "", at))
	must(s.PutChatChannel(ctx, cp.ChatChannel{Service: "slack", Enabled: true, Account: "T1", Name: "Acme 2", UpdatedAt: at.Add(time.Minute)}))
	list, err := s.ChatChannels(ctx)
	must(err)
	if len(list) != 2 || list[0].Service != "google-chat" || list[0].ReceivedAt != nil {
		t.Fatalf("%+v", list)
	}
	if c := list[1]; !c.Enabled || c.Name != "Acme 2" || !c.UpdatedAt.Equal(at.Add(time.Minute)) || !c.ReceivedAt.Equal(at.Add(3*time.Second)) ||
		!c.SentAt.Equal(at.Add(time.Second)) || !c.FailedAt.Equal(at.Add(2*time.Second)) || c.Failure != "recusou" {
		t.Errorf("%+v", c)
	}

	// O código vale uma vez, no serviço dele e até o prazo; o novo toma o lugar do anterior.
	link := cp.ChatLink{Service: "slack", Account: "U1", Name: "ana", Channel: "D1", CreatedAt: at}
	take := func(hash string, l cp.ChatLink) error {
		_, err := s.TakeChatCode(ctx, hash, l)
		return err
	}
	must(s.PutChatCode(ctx, ana.ID, "slack", "velho", at.Add(time.Minute)))
	must(s.PutChatCode(ctx, ana.ID, "slack", "novo", at.Add(time.Minute)))
	want(take("velho", link), cp.ErrNotFound)
	late, elsewhere := link, link
	late.CreatedAt, elsewhere.Service = at.Add(time.Minute), "google-chat"
	want(take("novo", late), cp.ErrNotFound)
	want(take("novo", elsewhere), cp.ErrNotFound)
	got, err := s.TakeChatCode(ctx, "novo", link)
	if err != nil || got.UserID != ana.ID {
		t.Fatalf("%+v %v", got, err)
	}
	want(take("novo", link), cp.ErrNotFound)

	// Os fios, um por sessão.
	must(s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-1", OwnerID: ana.ID, State: cp.StateRunning}, cp.Quota{Owned: 5, Running: 5}))
	must(s.CreateSandbox(ctx, cp.Sandbox{ID: "sbx-2", OwnerID: ana.ID, State: cp.StateRunning}, cp.Quota{Owned: 5, Running: 5}))
	thread := cp.ChatThread{ID: "cht-1", UserID: ana.ID, Service: "slack", SandboxID: "sbx-1", Session: "s1", SessionCreatedAt: at, Channel: "D1", Thread: "1.1", ToldAt: at}
	must(s.PutChatThread(ctx, thread))
	thread.ID, thread.Thread, thread.Awaiting, thread.Muted, thread.ToldAt = "cht-x", "1.2", true, true, at.Add(time.Second)
	must(s.PutChatThread(ctx, thread))
	other := thread
	other.ID, other.SandboxID, other.Thread, other.Awaiting = "cht-2", "sbx-2", "2.1", false
	must(s.PutChatThread(ctx, other))
	orphan := thread
	orphan.SandboxID = "sbx-9"
	want(s.PutChatThread(ctx, orphan), cp.ErrNotFound)
	orphan = thread
	orphan.UserID = bia.ID
	want(s.PutChatThread(ctx, orphan), cp.ErrNotFound)
	threads := func(f cp.ChatThreadFilter) []string {
		t.Helper()
		list, err := s.ChatThreads(ctx, f)
		must(err)
		out := []string{}
		for _, o := range list {
			out = append(out, o.ID)
		}
		return out
	}
	for name, c := range map[string]struct {
		f    cp.ChatThreadFilter
		want []string
	}{
		"todos":           {cp.ChatThreadFilter{}, []string{"cht-1", "cht-2"}},
		"que esperam":     {cp.ChatThreadFilter{Awaiting: true}, []string{"cht-1"}},
		"de um fio":       {cp.ChatThreadFilter{Service: "slack", Channel: "D1", Thread: "2.1"}, []string{"cht-2"}},
		"de uma sessão":   {cp.ChatThreadFilter{UserID: ana.ID, SandboxID: "sbx-1", Session: "s1"}, []string{"cht-1"}},
		"de outra pessoa": {cp.ChatThreadFilter{UserID: bia.ID}, []string{}},
	} {
		if got := threads(c.f); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", name, got)
		}
	}
	if saved, _ := s.ChatThreads(ctx, cp.ChatThreadFilter{Thread: "1.2"}); len(saved) != 1 || !saved[0].Muted || !saved[0].Awaiting || !saved[0].ToldAt.Equal(at.Add(time.Second)) || !saved[0].SessionCreatedAt.Equal(at) {
		t.Errorf("%+v", saved)
	}
	must(s.DeleteSandbox(ctx, "sbx-2"))
	if got := threads(cp.ChatThreadFilter{}); !slices.Equal(got, []string{"cht-1"}) {
		t.Errorf("a sandbox leva os fios dela: %v", got)
	}

	// A mesma conta ligada de novo só troca a conversa. A de outra pessoa não se toma, e quem
	// tenta fica com a que tinha.
	must(s.PutChatCode(ctx, ana.ID, "slack", "outra-vez", at.Add(time.Minute)))
	link.Channel = "D2"
	must(take("outra-vez", link))
	if l, err := s.ChatAccount(ctx, "slack", "U1"); err != nil || l.Channel != "D2" || l.UserID != ana.ID || l.Name != "ana" {
		t.Errorf("%+v %v", l, err)
	}
	if len(threads(cp.ChatThreadFilter{})) != 1 {
		t.Error("os fios da mesma conta ficam")
	}
	must(s.PutChatCode(ctx, bia.ID, "slack", "bia-1", at.Add(time.Minute)))
	must(take("bia-1", cp.ChatLink{Service: "slack", Account: "U2", Channel: "D3", CreatedAt: at}))
	must(s.PutChatCode(ctx, bia.ID, "slack", "bia-2", at.Add(time.Minute)))
	want(take("bia-2", link), cp.ErrChatTaken)
	want(take("bia-2", link), cp.ErrNotFound)
	if mine, err := s.ChatLinks(ctx, bia.ID); err != nil || len(mine) != 1 || mine[0].Account != "U2" {
		t.Errorf("%+v %v", mine, err)
	}
	if all, err := s.ChatLinks(ctx, ""); err != nil || len(all) != 2 {
		t.Errorf("%+v %v", all, err)
	}
	// Trocar de conta apaga os fios da anterior.
	must(s.PutChatCode(ctx, ana.ID, "slack", "troca", at.Add(time.Minute)))
	must(take("troca", cp.ChatLink{Service: "slack", Account: "U3", Channel: "D4", CreatedAt: at}))
	if got := threads(cp.ChatThreadFilter{}); len(got) != 0 {
		t.Errorf("fios de outra conta: %v", got)
	}
	_, err = s.ChatAccount(ctx, "slack", "U1")
	want(err, cp.ErrNotFound)
	must(s.DeleteChatLink(ctx, ana.ID, "slack"))
	want(s.DeleteChatLink(ctx, ana.ID, "slack"), cp.ErrNotFound)

	// As mensagens: uma vez cada, contadas por conta, e as que se perderam aparecem uma vez.
	msg := cp.ChatMessage{Service: "slack", ID: "Ev1", Account: "U2", Channel: "D3", Thread: "9.9", ReceivedAt: at}
	count := func(m cp.ChatMessage) int {
		t.Helper()
		n, err := s.TakeChatMessage(ctx, m, at.Add(-time.Minute))
		must(err)
		return n
	}
	if count(msg) != 1 {
		t.Error("a primeira")
	}
	_, err = s.TakeChatMessage(ctx, msg, at)
	want(err, cp.ErrConflict)
	second, third := msg, msg
	second.ID, second.ReceivedAt = "Ev2", at.Add(time.Second)
	third.ID, third.Account = "Ev3", "U9"
	if count(second) != 2 || count(third) != 1 {
		t.Error("a conta é de cada pessoa")
	}
	must(s.EndChatMessage(ctx, "slack", "Ev3"))
	want(s.EndChatMessage(ctx, "slack", "Ev9"), cp.ErrNotFound)
	lost, err := s.LostChatMessages(ctx, at, at.Add(-time.Hour))
	if err != nil || len(lost) != 1 || lost[0].ID != "Ev1" || lost[0].Thread != "9.9" || lost[0].Channel != "D3" || !lost[0].ReceivedAt.Equal(at) {
		t.Errorf("%+v %v", lost, err)
	}
	if lost, err = s.LostChatMessages(ctx, at, at.Add(time.Millisecond)); err != nil || len(lost) != 0 {
		t.Errorf("uma vez só: %+v %v", lost, err)
	}
	if count(msg) != 2 {
		t.Error("as antigas são apagadas; a que ainda espera, não")
	}

	// Outro app não herda as contas; apagar o canal leva tudo.
	must(s.PutChatChannel(ctx, cp.ChatChannel{Service: "slack", Enabled: true, Account: "T2", UpdatedAt: at}))
	if all, _ := s.ChatLinks(ctx, ""); len(all) != 0 {
		t.Errorf("contas de outro app: %+v", all)
	}
	must(s.DeleteChatChannel(ctx, "slack"))
	want(s.DeleteChatChannel(ctx, "slack"), cp.ErrNotFound)
}
