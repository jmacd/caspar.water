package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalReportFollowsPromotionOrder(t *testing.T) {
	var out bytes.Buffer
	if err := report(&out, nil, "", false, true); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 6 {
		t.Fatal(out.String())
	}
	for i, want := range []string{"collector septicstation", "collector pumphouse", "collector gateway", "watertown staging", "watertown production"} {
		if got := strings.Join(strings.Fields(lines[i+1])[:2], " "); got != want {
			t.Errorf("row %d: got %s, want %s", i, got, want)
		}
	}
}

func TestPromotionRequiresOneSuccessfulStagedDigest(t *testing.T) {
	a, b := "sha256:"+strings.Repeat("a", 64), "sha256:"+strings.Repeat("b", 64)
	const selected = "selected latest-arm64\n"
	for _, tc := range []struct {
		state, digest, want string
		failed              bool
	}{
		{"success", a, a, false},
		{"success", b, "", false},
		{"running", a, "", false},
		{"failed", a, "", true},
		{"success", "latest-arm64", "", true},
	} {
		report := selected + "water-staging success " + a + " 0.165.228\nsite-staging " + tc.state + " " + tc.digest + " 0.165.228\n"
		r, err := parseImageReport("staging", report)
		if r.digest != tc.want || (err != nil) != tc.failed {
			t.Errorf("%s: got %+v, %v", report, r, err)
		}
	}
	r, err := parseImageReport("staging", selected+"site-staging unobserved - -\ncache "+a+" 0.165.228\n")
	if err != nil || r.digest != "" || r.running != "-" || !strings.Contains(r.status, "cached") {
		t.Fatalf("cache is not evidence of a run: %+v, %v", r, err)
	}
}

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
