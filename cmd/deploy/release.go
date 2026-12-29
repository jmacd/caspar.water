package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"time"

	"gopkg.in/yaml.v3"
)

// Only successful pushes to main publish a release. PR/branch artifacts
// expire, and the current checkout can have a different Collector version.
func latestRelease() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	api := func(path string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "gh", "api", "--hostname", "github.com",
			"-H", "Accept: application/vnd.github.raw+json", "repos/jmacd/caspar.water/"+path)
		return output(ctx, cmd)
	}
	data, err := api("actions/workflows/watermon.yml/runs?branch=main&event=push&status=success&per_page=1")
	if err != nil {
		return "", err
	}
	return releaseFromRun(data, api)
}

func releaseFromRun(data []byte, api func(string) ([]byte, error)) (string, error) {
	var result struct {
		Runs []struct {
			Number int    `json:"run_number"`
			SHA    string `json:"head_sha"`
		} `json:"workflow_runs"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return "", err
	}
	if result.Runs == nil {
		return "", errors.New("missing workflow_runs in GitHub response")
	}
	if len(result.Runs) == 0 {
		return "none", nil
	}
	run := result.Runs[0]
	if run.Number <= 0 || !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(run.SHA) {
		return "", errors.New("invalid Watermon workflow run")
	}
	manifest, err := api("contents/collector/build.yaml?ref=" + run.SHA)
	if err != nil {
		return "", err
	}
	var build struct {
		Dist struct{ Version string }
	}
	if err := yaml.Unmarshal(manifest, &build); err != nil {
		return "", err
	}
	version := fmt.Sprintf("%s-%d", build.Dist.Version, run.Number)
	if !releaseVersion.MatchString(version) {
		return "", fmt.Errorf("invalid published version %q", version)
	}
	return version, nil
}
