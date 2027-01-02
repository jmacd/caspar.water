package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
)

// Compare only known inputs. A rendered file has no byte-for-byte Git
// counterpart, even when its template is tracked.
type configSource struct {
	gitPath, stateRoot, address, trigger string
}

func configReference(instance, file string) (configSource, error) {
	switch instance {
	case "pumphouse", "septicstation":
		if file == "config.yaml" || file == "collector.service" {
			return configSource{"terraform/station/" + instance + "/" + file, instance, fmt.Sprintf("null_resource.config_file[%q]", file), "src_hash"}, nil
		}
	case "gateway":
		switch file {
		case "config.yaml":
			return configSource{"", "watershop", "null_resource.collector", "config_hash"}, nil
		case "collector.service":
			return configSource{"", "watershop", "null_resource.collector", "service_hash"}, nil
		case "collector-retry.timer":
			return configSource{"terraform/station/watershop/collector-retry.timer", "watershop", "null_resource.collector", "timer_hash"}, nil
		}
	case "staging", "production":
		switch file {
		case "water.yaml", "septic.yaml":
			return configSource{gitPath: "config/" + file}, nil
		case "analytics-staging.yaml":
			if instance == "staging" {
				return configSource{stateRoot: "watershop", address: "local_file.analytics_config"}, nil
			}
		case "site-staging.yaml", "noyo-staging.yaml", "site-prod.yaml", "noyo-prod.yaml":
			if strings.HasSuffix(file, "-staging.yaml") != (instance == "staging") {
				break
			}
			site, _, _ := strings.Cut(file, "-")
			return configSource{stateRoot: "watershop", address: fmt.Sprintf("local_file.%s_site_configs[%q]", instance, site)}, nil
		}
	case "selfmon":
		if file == "watershop-selfmon.yaml" {
			return configSource{gitPath: "config/" + file}, nil
		}
	case "cloud":
		switch file {
		case "site.yaml":
			return configSource{gitPath: "config/site.yaml"}, nil
		case "analytics-prod.yaml":
			return configSource{"", "cloud", "null_resource.analytics_runtime", "config_hash"}, nil
		case "pond-native@analytics-prod.timer":
			return configSource{"", "cloud", "null_resource.analytics_runtime", "timer_hash"}, nil
		}
	}
	switch file {
	case "run.sh", "pond.sh", "pond-native.sh", "pond-lock.sh", "record-run.py",
		"run-analytics.sh", "run-selfmon.sh", "measure-pond.sh", "sync-selfmon-templates.sh":
		return configSource{gitPath: "config/scripts/" + file}, nil
	case "pond@.service", "pond-native@.service", "pond-selfmon@.service", "pond-native@.timer":
		return configSource{gitPath: "config/systemd/" + file}, nil
	}
	if prefix, name, ok := strings.Cut(file, "@"); ok && (prefix == "pond" || prefix == "pond-selfmon") {
		if key, ok := strings.CutSuffix(name, ".timer"); ok && key != "" {
			return configSource{stateRoot: "watershop", address: fmt.Sprintf("local_file.timer_files[%q]", key)}, nil
		}
	}
	return configSource{}, fmt.Errorf("no file reference for %s/%s", instance, file)
}

func stateChecksum(state map[string]json.RawMessage, source configSource) (string, error) {
	address := source.address
	raw := state[address]
	if len(raw) == 0 {
		return "", fmt.Errorf("missing active state for %s", address)
	}
	var attrs struct {
		Content  string `json:"content_sha256"`
		Triggers struct {
			Config  string `json:"config_hash"`
			Source  string `json:"src_hash"`
			Service string `json:"service_hash"`
			Timer   string `json:"timer_hash"`
		}
	}
	if err := json.Unmarshal(raw, &attrs); err != nil {
		return "", fmt.Errorf("invalid checksum attributes for %s: %w", address, err)
	}
	value := attrs.Content
	switch source.trigger {
	case "":
	case "config_hash":
		value = attrs.Triggers.Config
	case "src_hash":
		value = attrs.Triggers.Source
	case "service_hash":
		value = attrs.Triggers.Service
	case "timer_hash":
		value = attrs.Triggers.Timer
	default:
		return "", fmt.Errorf("unknown checksum field for %s", address)
	}
	if !digestPattern.MatchString("sha256:" + value) {
		return "", fmt.Errorf("missing or invalid file checksum for %s", address)
	}
	return value, nil
}

func configResult(host, git, tf string) (string, error) {
	if git == "-" && tf == "-" {
		return "unknown", errors.New("no file reference available")
	}
	if !digestPattern.MatchString("sha256:" + host) {
		return "unknown", errors.New("missing or invalid host checksum")
	}
	if (git != "-" && git != host) || (tf != "-" && tf != host) {
		return "differs", errors.New("file differs from reference")
	}
	return "match", nil
}

type configBaseline struct {
	root, head string
	states     map[string]map[string]json.RawMessage
}

func newConfigBaseline(root, ref string) (*configBaseline, error) {
	if ref == "" {
		ref = "HEAD"
	}
	data, err := exec.Command("git", "-C", root, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}").Output()
	if err != nil {
		return nil, fmt.Errorf("resolving local Git revision %q: %w", ref, err)
	}
	return &configBaseline{root, strings.TrimSpace(string(data)), make(map[string]map[string]json.RawMessage)}, nil
}

func (b configBaseline) hashes(source configSource) (string, string, error) {
	git, tf := "-", "-"
	var failures []error
	if source.gitPath != "" {
		blob, err := exec.Command("git", "-C", b.root, "cat-file", "blob", b.head+":"+source.gitPath).Output()
		if err != nil {
			failures = append(failures, fmt.Errorf("reading %.8s:%s: %w", b.head, source.gitPath, err))
			git = "unknown"
		} else {
			git = fmt.Sprintf("%x", sha256.Sum256(blob))
		}
	}
	if source.address != "" {
		state, ok := b.states[source.stateRoot]
		if !ok {
			var err error
			state, err = activeState(filepath.Join(b.root, "terraform", "station", source.stateRoot, "terraform.tfstate"))
			if err != nil {
				return git, "unknown", errors.Join(append(failures, fmt.Errorf("%s: %w", source.stateRoot, err))...)
			}
			b.states[source.stateRoot] = state
		}
		hash, err := stateChecksum(state, source)
		tf = unknown(hash)
		if err != nil {
			failures = append(failures, err)
		}
	}
	return git, tf, errors.Join(failures...)
}

type fileCheck struct {
	instance, file, host, git, tf, result string
	err                                   error
}

func (b configBaseline) checks(stations []*stationRow, runtimes []*runtimeRow) []fileCheck {
	var checks []fileCheck
	check := func(instance, file, host string, probeErr error) {
		source, sourceErr := configReference(instance, file)
		git, tf, readErr := b.hashes(source)
		err := errors.Join(probeErr, sourceErr, readErr)
		result := "unknown"
		if err == nil {
			result, err = configResult(host, git, tf)
		}
		checks = append(checks, fileCheck{instance, file, unknown(host), git, tf, result, err})
	}
	for _, r := range stations {
		hash, _, _ := strings.Cut(r.live.config, " ")
		check(r.name, "config.yaml", hash, r.err)
		for _, unit := range r.live.units {
			hash, path, _ := strings.Cut(unit, "  ")
			check(r.name, filepath.Base(path), hash, nil)
		}
	}
	for _, r := range runtimes {
		if r.jobsErr != nil {
			checks = append(checks, fileCheck{r.tier, "-", "unknown", "-", "-", "unknown", r.jobsErr})
			continue
		}
		for _, j := range append(r.jobs.Jobs, r.jobs.Launchers...) {
			var probeErr error
			if j.Error != "" {
				probeErr = errors.New(j.Error)
			}
			check(r.tier, j.File, j.SHA256, probeErr)
		}
	}
	return checks
}

func (b configBaseline) compare(out io.Writer, checks []fileCheck) error {
	color := terminalColors(out)
	var rows []string
	var failures []error
	for _, c := range checks {
		if c.err != nil {
			failures = append(failures, fmt.Errorf("%s/%s: %w", c.instance, c.file, c.err))
		}
		rows = append(rows, fmt.Sprintf("%s\t%s\t%.8s\t%.8s\t%.8s\t%s",
			c.instance, c.file, c.host, c.git, c.tf, color.status(c.result, c.result != "match", false)))
	}
	if err := printTable(out, color, "Instance\tFile\tHost\tGit\tTF state\tResult", rows); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "%d checks, %d issues. SHA-256 prefixes vs Git %.8s and local TF state.\n", len(rows), len(failures), b.head)
	return errors.Join(append(failures, err)...)
}
