package main

import (
	"testing"
	"time"
)

func TestRemoteConfirmation(t *testing.T) {
	defer func() { pendingWarning = nil }()
	r := request{Op: "put"}
	ask := func() {
		if confirmRemote(r, []string{"a", "b"}) == nil {
			t.Fatal("missing confirmation")
		}
		r.Confirmation = pendingWarning.token
	}
	ask()
	if confirmRemote(r, []string{"b", "a"}) != nil {
		t.Fatal("same change rejected")
	}
	ask()
	r.Data.Stopped = true
	ask()
	pendingWarning.until = time.Now().Add(-time.Second)
	ask()
	r.Op = "retry"
	ask()
	if confirmRemote(r, []string{"a"}) == nil {
		t.Fatal("different nodes accepted")
	}
}
