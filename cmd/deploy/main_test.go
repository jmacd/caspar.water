package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstalledPackageIsNotNecessarilyRunning(t *testing.T) {
	const service = `Debian=arm64
LoadState=loaded
ActiveState=active
SubState=running
Package=watermon|installed|arm64|0.167.0-42|abcdef|123456
`
	want := target{Architecture: "arm64", Version: "0.167.0-42"}
	for _, tc := range []struct {
		report, status string
		failed         bool
	}{
		{"Path=/data/debian/bin/collector\nKind=standalone\nVersion=watermon version 0.166.0", "package inactive", false},
		{"Path=/usr/bin/watermon\nKind=package\nVersion=watermon version 0.167.0-41", "version mismatch", true},
		{"Path=/usr/bin/watermon\nKind=package\nVersion=watermon version 0.167.0-42", "current", false},
	} {
		o, err := parseObservation(service + tc.report)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := o.status(want); got != tc.status || (err != nil) != tc.failed {
			t.Errorf("%s: got %q, %v", tc.report, got, err)
		}
	}
	if _, err := parseObservation(service); err == nil {
		t.Fatal("accepted an active service without a running version")
	}
}

func TestReleaseUsesPublishedRevision(t *testing.T) {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	api := func(path string) ([]byte, error) {
		if path != "contents/collector/build.yaml?ref="+sha {
			t.Fatalf("unexpected GitHub path: %s", path)
		}
		return []byte("dist:\n  version: 0.167.0\n"), nil
	}
	run := []byte(`{"workflow_runs":[{"head_sha":"` + sha + `","run_number":42}]}`)
	if got, err := releaseFromRun(run, api); err != nil || got != "0.167.0-42" {
		t.Fatalf("got %q, %v", got, err)
	}
	if got, err := releaseFromRun([]byte(`{"workflow_runs":[]}`), api); err != nil || got != "none" {
		t.Fatalf("empty release history: got %q, %v", got, err)
	}
	if _, err := releaseFromRun([]byte(`{}`), api); err == nil {
		t.Fatal("missing runs must not look like an empty release history")
	}
	denied := errors.New("access denied")
	if _, err := releaseFromRun(run, func(string) ([]byte, error) { return nil, denied }); !errors.Is(err, denied) {
		t.Fatalf("manifest lookup failed: %v", err)
	}
}

func TestDoctorRejectsPartialAndStaleState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "terraform.tfstate")
	state := `{"version":4,"resources":[
		{"mode":"managed","type":"null_resource","name":"collector","instances":[{}]},
		{"mode":"managed","type":"null_resource","name":"watershop","instances":[{"status":"tainted"},{"deposed":"old"}]},
		{"mode":"managed","type":"null_resource","name":"binary","instances":[{"index_key":"edgemon"}]}
	]}`
	if err := os.WriteFile(path, []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkState(path, []string{"null_resource.collector", `null_resource.binary["edgemon"]`}); err != nil {
		t.Fatal(err)
	}
	for _, missing := range []string{"null_resource.watershop", `null_resource.binary["collector"]`} {
		if err := checkState(path, []string{missing}); err == nil || !strings.Contains(err.Error(), missing) {
			t.Fatalf("expected a diagnostic for %s, got %v", missing, err)
		}
	}
}
