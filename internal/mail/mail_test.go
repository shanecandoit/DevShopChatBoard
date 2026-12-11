package mail

import (
	"path/filepath"
	"testing"
)

func TestSendAndRead(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "mail")}
	direct := &Message{From: "sr-dev", To: []string{"jr-dev"}, Cc: []string{"sec"}, Subject: "Review", Body: "two things\n1. x\n"}
	broadcast := &Message{From: "cto", To: []string{Team}, Subject: "Plan is up", Body: "see plan.md\n"}
	for _, m := range []*Message{direct, broadcast} {
		if err := s.Send(m); err != nil {
			t.Fatal(err)
		}
	}
	if direct.ID != "0001" || broadcast.ID != "0002" {
		t.Fatalf("IDs = %s, %s", direct.ID, broadcast.ID)
	}

	cases := []struct {
		m    *Message
		role string
		want bool
	}{
		{direct, "jr-dev", true},
		{direct, "sec", true}, // copied
		{direct, "qa", false},
		{broadcast, "qa", true},
		{broadcast, "user", true},
		{broadcast, "cto", false}, // the sender doesn't get their own broadcast
	}
	for _, c := range cases {
		if got := c.m.IsFor(c.role); got != c.want {
			t.Errorf("message %s IsFor(%s) = %v, want %v", c.m.ID, c.role, got, c.want)
		}
	}

	got, err := s.Get("1")
	if err != nil {
		t.Fatal(err)
	}
	if !got.MarkRead("jr-dev") || got.MarkRead("jr-dev") {
		t.Error("MarkRead should report true once, then false")
	}
	if err := s.Save(got); err != nil {
		t.Fatal(err)
	}
	all, err := s.List()
	if err != nil || len(all) != 2 {
		t.Fatalf("List() = %v, %v", all, err)
	}
	if !all[0].IsReadBy("jr-dev") || all[0].Body != direct.Body {
		t.Errorf("round trip lost data: %+v", all[0])
	}
	if _, err := s.Get("../cards/DS-001"); err == nil {
		t.Error("Get with a path should fail")
	}
}
