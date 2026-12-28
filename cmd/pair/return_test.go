package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMainOnlyIgnoresUnstagedChildDrift(t *testing.T) {
	dir, _ := commits(t)
	r := repo{dir: dir, branch: "main", head: "tip", base: "tip", child: "watertown",
		pin:      pins{head: "pin", stage: [4]string{"pin"}},
		checkout: &repo{head: "newer", unstaged: []string{"inside.txt"}}}
	if reason, err := r.holdReason(); reason != "" || err != nil {
		t.Fatalf("independent child work blocked the parent: %s, %v", reason, err)
	}
	r.pin.stage[0] = "newer"
	if reason, err := r.holdReason(); reason == "" || err != nil {
		t.Fatalf("staged pin must block the parent: %s, %v", reason, err)
	}
	r.pin.stage = [4]string{"", "base", "ours", "theirs"}
	if reason, err := r.holdReason(); !strings.Contains(reason, "conflict") || err != nil {
		t.Fatalf("conflicted pin must block the parent: %s, %v", reason, err)
	}
}

func TestMainRequiresConfirmationAndUnchangedPlan(t *testing.T) {
	dir, commit := commits(t)
	base := commit("", "original")
	tip := commit(base, "next")
	setRef := func(ref, oid string) {
		t.Helper()
		if _, err := git(dir, "update-ref", ref, oid); err != nil {
			t.Fatal(err)
		}
	}
	setRef("refs/heads/main", base)
	setRef("refs/remotes/origin/main", tip)
	step, err := planMain(dir)
	if err != nil || step.action == "" {
		t.Fatalf("expected fast-forward: %+v, %v", step, err)
	}
	respond := func(answer string) error {
		return confirmMain([]mainStep{step}, strings.NewReader(answer), io.Discard)
	}
	for _, answer := range []string{"", "\n", "no\n"} {
		if err := respond(answer); err != nil {
			t.Fatal(err)
		}
		if err := step.checkCheckout("main", base); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "new.txt")
	if err := os.WriteFile(file, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := respond("y\n"); err == nil {
		t.Fatal("ignored new work since preview")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := respond("yes\n"); err != nil {
		t.Fatal(err)
	}
	if err := step.checkCheckout("main", tip); err != nil {
		t.Fatal(err)
	}
	setRef("refs/remotes/origin/main", commit(base, "different history"))
	if next, err := planMain(dir); err != nil || next.action != "" || !strings.Contains(next.reason, "outside") {
		t.Fatalf("diverged main must be preserved: %+v, %v", next, err)
	}
}
