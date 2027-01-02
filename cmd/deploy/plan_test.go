package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestPlanScopesTheSharedUploadToWatershop(t *testing.T) {
	plan := reportOptions{status: true, planService: "watertown"}
	if got := plan.runtimeTargets("staging"); !slices.Equal(got, []string{"staging", "production", "selfmon"}) {
		t.Fatalf("staging preview missing shared consumers: %v", got)
	}
	if got := plan.runtimeTargets("cloud"); !slices.Equal(got, []string{"cloud"}) {
		t.Fatalf("cloud preview reached another host: %v", got)
	}
	if got := (reportOptions{status: true}).runtimeTargets("staging"); !slices.Equal(got, []string{"staging"}) {
		t.Fatalf("ordinary inspection reached another tier: %v", got)
	}
	for _, args := range [][]string{
		{"plan", "watertown", "gateway"},
		{"plan", "collector", "production"},
		{"plan", "watertown", "staging", "--apply"},
		{"plan", "collector", "pumphouse", "--local"},
	} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestPreviewShowsSharedAndOutsideChangesOnce(t *testing.T) {
	old, newHash := strings.Repeat("a", 64), strings.Repeat("b", 64)
	checks := []fileCheck{
		{"staging", "run.sh", old, newHash, "-", "differs", errors.New("differs")},
		{"production", "run.sh", old, newHash, "-", "differs", errors.New("differs")},
		{"selfmon", "run-selfmon.sh", old, newHash, "-", "differs", errors.New("differs")},
		{"staging", "site-staging.yaml", old, "-", old, "match", nil},
	}
	var out bytes.Buffer
	if err := (configBaseline{head: newHash}).preview(&out, "watertown", "staging", checks); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.Count(got, "run.sh") != 1 || !strings.Contains(got, "staging, production") ||
		!strings.Contains(got, "shared change") || !strings.Contains(got, "outside target") ||
		strings.Contains(got, "site-staging.yaml") || !strings.Contains(got, "TF state only: 1") {
		t.Fatal(got)
	}
}

func TestPreviewReportsInconsistentOrMissingEvidence(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, tc := range []struct {
		checks []fileCheck
		want   string
	}{
		{[]fileCheck{
			{"staging", "run.sh", a, a, "-", "match", nil},
			{"production", "run.sh", b, a, "-", "differs", errors.New("differs")},
		}, "inconsistent checksums"},
		{[]fileCheck{{"staging", "site-staging.yaml", a, "-", b, "differs", errors.New("differs")}}, "Terraform state"},
		{[]fileCheck{{"production", "-", "unknown", "-", "-", "unknown", errors.New("unreachable")}}, "unreachable"},
	} {
		var out bytes.Buffer
		err := (configBaseline{head: b}).preview(&out, "watertown", "staging", tc.checks)
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(out.String(), "No differences") {
			t.Errorf("got %s, %v", out.String(), err)
		}
	}
}
