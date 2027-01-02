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

// Compare only known YAML inputs. A rendered file has no byte-for-byte Git
// counterpart, even when its template is tracked.
type configSource struct {
	gitPath, stateRoot, address string
}

func configReference(instance, file string) (configSource, error) {
	switch instance {
	case "pumphouse", "septicstation":
		return configSource{"terraform/station/" + instance + "/config.yaml", instance, `null_resource.config_file["config.yaml"]`}, nil
	case "gateway":
		return configSource{"", "watershop", "null_resource.collector"}, nil
	case "staging", "production":
		switch file {
		case "water.yaml", "septic.yaml":
			return configSource{gitPath: "config/" + file}, nil
		case "analytics-staging.yaml":
			if instance == "staging" {
				return configSource{"", "watershop", "local_file.analytics_config"}, nil
			}
		case "site-staging.yaml", "noyo-staging.yaml", "site-prod.yaml", "noyo-prod.yaml":
			if strings.HasSuffix(file, "-staging.yaml") != (instance == "staging") {
				break
			}
			site, _, _ := strings.Cut(file, "-")
			return configSource{"", "watershop", fmt.Sprintf("local_file.%s_site_configs[%q]", instance, site)}, nil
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
			return configSource{"", "cloud", "null_resource.analytics_runtime"}, nil
		}
	}
	return configSource{}, fmt.Errorf("no YAML reference for %s/%s", instance, file)
}

func stateChecksum(state map[string]json.RawMessage, address string) (string, error) {
	raw := state[address]
	if len(raw) == 0 {
		return "", fmt.Errorf("missing active state for %s", address)
	}
	var attrs struct {
		Content  string `json:"content_sha256"`
		Triggers struct {
			Config string `json:"config_hash"`
			Source string `json:"src_hash"`
		}
	}
	if err := json.Unmarshal(raw, &attrs); err != nil {
		return "", fmt.Errorf("invalid checksum attributes for %s: %w", address, err)
	}
	value := attrs.Content
	switch address {
	case "null_resource.collector", "null_resource.analytics_runtime":
		value = attrs.Triggers.Config
	case `null_resource.config_file["config.yaml"]`:
		value = attrs.Triggers.Source
	}
	if !digestPattern.MatchString("sha256:" + value) {
		return "", fmt.Errorf("missing or invalid YAML checksum for %s", address)
	}
	return value, nil
}

func configResult(host, git, tf string) (string, error) {
	if git == "-" && tf == "-" {
		return "unknown", errors.New("no YAML reference available")
	}
	if !digestPattern.MatchString("sha256:" + host) {
		return "unknown", errors.New("missing or invalid host checksum")
	}
	if (git != "-" && git != host) || (tf != "-" && tf != host) {
		return "differs", errors.New("YAML differs from reference")
	}
	return "match", nil
}

type configBaseline struct {
	root, head string
	states     map[string]map[string]json.RawMessage
}

func (b configBaseline) hashes(source configSource) (string, string, error) {
	git, tf := "-", "-"
	var failures []error
	if source.gitPath != "" {
		blob, err := exec.Command("git", "-C", b.root, "cat-file", "blob", b.head+":"+source.gitPath).Output()
		if err != nil {
			failures = append(failures, fmt.Errorf("reading HEAD:%s: %w", source.gitPath, err))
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
		hash, err := stateChecksum(state, source.address)
		tf = unknown(hash)
		if err != nil {
			failures = append(failures, err)
		}
	}
	return git, tf, errors.Join(failures...)
}

func compareConfig(out io.Writer, root string, stations []*stationRow, runtimes []*runtimeRow) error {
	ref, err := exec.Command("git", "-C", root, "rev-parse", "--verify", "HEAD").Output()
	if err != nil {
		return fmt.Errorf("resolving HEAD: %w", err)
	}
	head := strings.TrimSpace(string(ref))
	color := terminalColors(out)
	var rows []string
	var failures []error
	baseline := configBaseline{root, head, make(map[string]map[string]json.RawMessage)}
	check := func(instance, file, host string, probeErr error) {
		source, sourceErr := configReference(instance, file)
		git, tf, readErr := baseline.hashes(source)
		err := errors.Join(probeErr, sourceErr, readErr)
		result := "unknown"
		if err == nil {
			result, err = configResult(host, git, tf)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("%s/%s: %w", instance, file, err))
		}
		rows = append(rows, fmt.Sprintf("%s\t%s\t%.8s\t%.8s\t%.8s\t%s",
			instance, file, unknown(host), git, tf, color.status(result, result != "match", false)))
	}
	for _, r := range stations {
		hash, _, _ := strings.Cut(r.live.config, " ")
		check(r.name, "config.yaml", hash, r.err)
	}
	for _, r := range runtimes {
		if r.jobsErr != nil {
			failures = append(failures, fmt.Errorf("%s: %w", r.tier, r.jobsErr))
			rows = append(rows, r.tier+"\t-\tunknown\t-\t-\t"+color.paint("1;31", "unknown"))
			continue
		}
		for _, j := range r.jobs.Jobs {
			var probeErr error
			if j.Error != "" {
				probeErr = errors.New(j.Error)
			}
			check(r.tier, j.File, j.SHA256, probeErr)
		}
	}
	if err := printTable(out, color, "Instance\tYAML\tHost\tGit HEAD\tTF state\tResult", rows); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "SHA-256 prefixes. Compared with HEAD %.8s and local Terraform state.\n", head)
	return errors.Join(append(failures, err)...)
}
