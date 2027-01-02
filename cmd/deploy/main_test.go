package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalReportFollowsPromotionOrder(t *testing.T) {
	var out bytes.Buffer
	if err := report(&out, nil, "", reportOptions{local: true}); err != nil {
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

func TestStatusOverviewKeepsDiagnosticsOptIn(t *testing.T) {
	var out bytes.Buffer
	opts := reportOptions{status: true, local: true}
	if err := report(&out, nil, "", opts); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.Count(got, "\n") != 9 || !strings.Contains(got, "selfmon") || !strings.Contains(got, "cloud") ||
		strings.Contains(got, "\x1b") || strings.Contains(got, "Promote to") {
		t.Fatalf("expected a plain seven-row summary and footer:\n%s", got)
	}
	out.Reset()
	opts.verbose = true
	if err := report(&out, nil, "staging", opts); err != nil || !strings.Contains(out.String(), "Promote to production") {
		t.Fatalf("verbose status: %v\n%s", err, out.String())
	}
}

func TestJobTableColorsPreserveAlignmentAndFailureText(t *testing.T) {
	r := jobReport{Jobs: []job{
		{Name: "site-staging", Active: "failed", Result: "exit-code", LastOK: "2027-01-02 06:00:09"},
		{Name: "water-staging", Active: "inactive", Timer: "active", Result: "success", End: "06:02"},
	}}
	var plain, colored bytes.Buffer
	if err := r.printTable(&plain, false); err != nil {
		t.Fatal(err)
	}
	if err := r.printTable(&colored, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(colored.String(), "\x1b[1;31mfailed") || !strings.Contains(colored.String(), "\x1b[32mOK") {
		t.Fatal(colored.String())
	}
	lines := strings.Split(strings.TrimSpace(plain.String()), "\n")
	if !strings.Contains(lines[1], "2027-01-02 06:00") || strings.Index(lines[1], "failed") != strings.Index(lines[2], "OK") {
		t.Fatal(plain.String())
	}
}

func TestJobEvidenceSeparatesInstalledObservedAndPromotable(t *testing.T) {
	const version = "0.335.274"
	j := job{Name: "water-staging", Active: "inactive", Result: "success", Timer: "active",
		End: "Sat 2027-01-02 06:00:00 UTC", Versions: []string{version}}
	r := runtimeRow{tier: "staging", image: imageReport{selected: "latest-arm64", cached: "0.336.280"}, jobs: jobReport{Jobs: []job{j}}}
	var out bytes.Buffer
	line, err := r.summary(false)
	if err != nil {
		t.Fatal(err)
	}
	r.details(&out)
	if line.disk != "0.336.280" || line.observed != "0.335.274" ||
		!strings.Contains(out.String(), "blocked: no verified staging digest") {
		t.Fatal(out.String())
	}
	second := j
	second.Name = "site-staging"
	for _, tc := range []struct {
		versions []string
		want     string
	}{
		{nil, "unknown"},
		{[]string{"0.331.255"}, "mixed"},
		{[]string{version}, version},
	} {
		second.Versions = tc.versions
		got, _, err := (jobReport{Jobs: []job{j, second}}).summary()
		if err != nil || got != tc.want {
			t.Errorf("second job %v: got %q, %v", tc.versions, got, err)
		}
	}
}

func TestJobFailureRetainsLastSuccessAndOtherJobs(t *testing.T) {
	r := jobReport{Package: "installed 0.331.255", Jobs: []job{
		{Name: "site-prod", Timer: "inactive", Enabled: "disabled", Active: "inactive"},
		{Name: "analytics-prod", Timer: "active", Active: "failed", Result: "exit-code", LastOK: "2027-01-02 04:10:00"},
	}}
	got, status, err := r.summary()
	if err == nil || !strings.Contains(err.Error(), "analytics-prod") || got != "unknown" || status != "1 failed, 1 disabled" {
		t.Fatalf("got %s, %s, %v", got, status, err)
	}
	var out bytes.Buffer
	r.details(&out)
	if !strings.Contains(out.String(), "Last success (UTC): 2027-01-02 04:10:00") {
		t.Fatal(out.String())
	}
	r.Jobs[1].Active, r.Jobs[1].Result = "activating", "success"
	if _, status, err := r.summary(); err != nil || status != "1 running, 1 disabled" {
		t.Fatalf("running job: %s, %v", status, err)
	}
}

func TestCollectorStatusExplainsNextHop(t *testing.T) {
	o := observation{
		service: "active/running", arch: "arm64", kind: "standalone", running: "0.166.0", installed: "-",
	}
	targets := map[string]target{"septicstation": {Architecture: "arm64"}, "pumphouse": {Architecture: "armhf"}}
	if got := o.promotion(stations[0], targets); !strings.Contains(got, "pumphouse: blocked") {
		t.Fatal(got)
	}
	o.kind, o.running, o.installed = "package", "0.167.0-4", "0.167.0-4"
	o.source, o.sparkplug = strings.Repeat("a", 40), strings.Repeat("b", 40)
	if got := o.promotion(stations[0], targets); !strings.Contains(got, "pumphouse: candidate 0.167.0-4 (armhf)") {
		t.Fatal(got)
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

func TestCollectorPromotionIsOneHop(t *testing.T) {
	for _, tc := range []struct{ name, host string }{
		{"septicstation", "root@pumphouse"},
		{"pumphouse", "watershop"},
	} {
		from, to, err := collectorRoute("promote", tc.name, "")
		if err != nil || from.name != tc.name || to.host != tc.host {
			t.Fatalf("%s: %v -> %v, %v", tc.name, from, to, err)
		}
	}
	for _, args := range [][]string{
		{"promote", "collector", "gateway"},
		{"promote", "collector", "watershop"},
		{"promote", "watertown", "production"},
		{"promote", "--local", "collector", "pumphouse"},
		{"install", "collector", "septicstation", "latest"},
		{"install", "collector", "gateway", "0.167.0-42"},
	} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestPromoteRunningReleaseAcrossArchitectures(t *testing.T) {
	const version = "0.167.0-42"
	o := observation{
		service: "active/running", kind: "package", arch: "arm64", packageArch: "arm64",
		running: version, installed: version, source: strings.Repeat("a", 40), sparkplug: strings.Repeat("b", 40),
	}
	release, err := o.release(target{Architecture: "arm64"})
	if err != nil {
		t.Fatal(err)
	}
	armhf := "sha256:" + strings.Repeat("2", 64)
	layer := func(arch, digest string) string {
		return `{"mediaType":"application/vnd.debian.binary-package","digest":"` + digest +
			`","annotations":{"org.opencontainers.image.title":"watermon_` + version + `_` + arch + `.deb"}}`
	}
	manifest := `{"annotations":{"org.opencontainers.image.version":"` + version +
		`","org.opencontainers.image.revision":"` + o.source + `","us.casparwater.sparkplug.revision":"` + o.sparkplug +
		`"},"layers":[` + layer("arm64", "sha256:"+strings.Repeat("1", 64)) + "," + layer("armhf", armhf) + `]}`
	got, digest, err := watermonLayer([]byte(manifest), release, "armhf")
	if err != nil || got != release || digest != armhf {
		t.Fatalf("got %+v, %q, %v", got, digest, err)
	}
	for _, bad := range []string{
		strings.ReplaceAll(manifest, "armhf", "amd64"),
		strings.ReplaceAll(manifest, "arm64", "armhf"),
		strings.ReplaceAll(manifest, o.source, strings.Repeat("c", 40)),
		strings.ReplaceAll(manifest, armhf, "unknown"),
	} {
		if _, _, err := watermonLayer([]byte(bad), release, "armhf"); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	o.kind = "standalone"
	if _, err := o.release(target{Architecture: "arm64"}); err == nil {
		t.Fatal("promoted an installed but inactive package")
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

func TestConfigComparisonUsesFullChecksumsAndAllApplicableReferences(t *testing.T) {
	hash := strings.Repeat("a", 64)
	other := hash[:63] + "b"
	for _, tc := range []struct{ host, git, tf, want string }{
		{hash, hash, "-", "match"},
		{hash, "-", hash, "match"},
		{hash, other, hash, "differs"},
		{hash, hash, other, "differs"},
		{hash, "-", "-", "unknown"},
		{hash[:8], hash, "-", "unknown"},
	} {
		got, err := configResult(tc.host, tc.git, tc.tf)
		if got != tc.want || (err == nil) != (tc.want == "match") {
			t.Errorf("%+v: %s, %v", tc, got, err)
		}
	}
}

func TestRenderedConfigUsesOnlyActiveStateForTheRequestedTier(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "terraform", "station", "watershop")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("a", 64)
	state := `{"version":4,"resources":[
		{"mode":"managed","type":"local_file","name":"staging_site_configs","instances":[
			{"index_key":"site","deposed":"old","attributes":{"content_sha256":"retired"}},
			{"index_key":"site","attributes":{"content_sha256":"` + hash + `"}},
			{"index_key":"noyo","attributes":{"content_sha256":"invalid"}}]},
		{"mode":"managed","type":"local_file","name":"production_site_configs","instances":[
			{"index_key":"site","status":"tainted","attributes":{"content_sha256":"` + hash + `"}}]}
	]}`
	if err := os.WriteFile(filepath.Join(dir, "terraform.tfstate"), []byte(state), 0600); err != nil {
		t.Fatal(err)
	}
	baseline := configBaseline{root: root, states: make(map[string]map[string]json.RawMessage)}
	for _, tc := range []struct{ tier, file, want string }{
		{"staging", "site-staging.yaml", hash},
		{"production", "site-prod.yaml", "unknown"},
		{"staging", "noyo-staging.yaml", "unknown"},
	} {
		source, err := configReference(tc.tier, tc.file)
		if err != nil {
			t.Fatal(err)
		}
		git, tf, err := baseline.hashes(source)
		if git != "-" || tf != tc.want || (err != nil) != (tc.want == "unknown") {
			t.Errorf("%s: got %s, %s, %v", tc.file, git, tf, err)
		}
	}
}

func TestLauncherChecksumsUseTheCorrectStateFields(t *testing.T) {
	config, service, timer := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	triggers := json.RawMessage(`{"triggers":{"config_hash":"` + config + `","service_hash":"` + service + `","timer_hash":"` + timer + `"}}`)
	state := map[string]json.RawMessage{
		"null_resource.collector":                        triggers,
		"null_resource.analytics_runtime":                triggers,
		`local_file.timer_files["water-staging"]`:        json.RawMessage(`{"content_sha256":"` + timer + `"}`),
		`null_resource.config_file["collector.service"]`: json.RawMessage(`{"triggers":{"src_hash":"` + service + `"}}`),
	}
	for _, tc := range []struct{ role, file, want string }{
		{"gateway", "config.yaml", config},
		{"gateway", "collector.service", service},
		{"gateway", "collector-retry.timer", timer},
		{"pumphouse", "collector.service", service},
		{"cloud", "pond-native@analytics-prod.timer", timer},
		{"staging", "pond@water-staging.timer", timer},
	} {
		source, err := configReference(tc.role, tc.file)
		if err != nil {
			t.Fatal(err)
		}
		got, err := stateChecksum(state, source)
		if err != nil || got != tc.want {
			t.Errorf("%s/%s: %q, %v", tc.role, tc.file, got, err)
		}
	}
	state["null_resource.collector"] = json.RawMessage(`{"triggers":{"config_hash":"` + config + `"}}`)
	source, err := configReference("gateway", "collector.service")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stateChecksum(state, source); err == nil {
		t.Fatal("used the YAML checksum in place of a missing service checksum")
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
