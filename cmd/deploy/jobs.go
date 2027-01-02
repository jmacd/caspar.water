package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

//go:embed jobs.py
var jobProbe string

type job struct {
	Name, Active, Result, Timer, Enabled string
	Start, End, LastOK, Next             string
	File, SHA256, Error                  string
	Versions                             []string
}

type jobReport struct {
	Arch, Package, Binary, Channel string
	Jobs                           []job
	Launchers                      []job
}

type runtimeRow struct {
	tier     string
	image    imageReport
	jobs     jobReport
	imageErr error
	jobsErr  error
}

func inspectJobs(role string, opts reportOptions) (jobReport, error) {
	command := append([]string{"python3", "-", role}, opts.probeArgs()...)
	if role == "cloud" {
		// Only Watershop has the deployment's cloud SSH alias.
		command = append(append([]string{"ssh"}, sshArgs("cloud")...), command...)
	}
	data, err := remote("watershop", 30*time.Second, strings.NewReader(jobProbe), command...)
	if err != nil {
		return jobReport{}, err
	}
	var report jobReport
	if err := json.Unmarshal(data, &report); err != nil {
		return jobReport{}, fmt.Errorf("reading job report: %w", err)
	}
	if len(report.Jobs) == 0 {
		return report, errors.New("no scheduled jobs found")
	}
	if opts.baseline != nil && opts.verbose && len(report.Launchers) == 0 {
		return report, errors.New("missing launcher checksums")
	}
	if opts.baseline == nil && (role == "cloud" || role == "selfmon") {
		version, installed := strings.CutPrefix(report.Package, "installed ")
		if !installed || !imageVersion.MatchString(version) || report.Binary != "pond "+version {
			return report, fmt.Errorf("native Watertown package %q, binary %q", report.Package, report.Binary)
		}
	}
	return report, nil
}

func (j job) state() (string, error) {
	switch {
	case j.Error != "":
		return "unknown", errors.New(j.Error)
	case j.Active == "failed":
		return "failed", fmt.Errorf("last run failed: %s", j.Result)
	case j.Timer == "inactive" && j.Enabled == "disabled":
		return "disabled", nil
	case j.Timer != "active":
		return "stopped", fmt.Errorf("%s timer is %s", j.Enabled, j.Timer)
	case j.Active == "activating" || j.Active == "active" || j.Active == "deactivating":
		return "running", nil
	case j.Result != "success":
		return "failed", fmt.Errorf("service result %q", j.Result)
	case j.End == "":
		return "waiting", nil
	default:
		return "OK", nil
	}
}

// A job's current or last invocation is independent of the mutable tag now
// cached on disk. Never use journal version labels to authorize a promotion.
func (r jobReport) summary() (observed, status string, err error) {
	counts := make(map[string]int)
	versions := make(map[string]bool)
	var failures []error
	missing := false
	for _, j := range r.Jobs {
		state, problem := j.state()
		counts[state]++
		if problem != nil {
			failures = append(failures, fmt.Errorf("%s: %w", j.Name, problem))
		}
		if state == "disabled" {
			continue
		}
		if len(j.Versions) == 0 {
			missing = true
		}
		for _, version := range j.Versions {
			versions[version] = true
		}
	}
	observed = "unknown"
	if len(versions) > 1 {
		observed = "mixed"
	} else if !missing {
		for version := range versions {
			observed = version
		}
	}
	var parts []string
	for _, state := range []string{"failed", "stopped", "unknown", "running", "waiting", "OK", "disabled"} {
		if n := counts[state]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, state))
		}
	}
	return observed, strings.Join(parts, ", "), errors.Join(failures...)
}

func unknown(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}

func (r runtimeRow) summary(local bool) (inventoryRow, error) {
	observed, status, err := r.jobs.summary()
	selected, disk := r.image.selected, r.image.cached
	if r.tier == "selfmon" || r.tier == "cloud" {
		selected = r.jobs.Channel
		disk = strings.TrimPrefix(r.jobs.Package, "installed ")
	}
	if local {
		observed, disk, status = "-", "-", "local only"
		switch r.tier {
		case "staging", "selfmon":
			selected = "latest"
		case "cloud":
			selected = "prod"
		}
	} else {
		if observed == "unknown" && r.image.digest != "" && err == nil && r.jobsErr == nil {
			observed = r.image.running
		}
		if r.image.status == "promotion pending" || r.image.status == "mixed builds" {
			status += "; " + r.image.status
		}
		if r.jobsErr != nil || r.imageErr != nil {
			status = "check failed"
		}
	}
	if digestPattern.MatchString(selected) {
		selected = selected[:19]
	}
	err = errors.Join(r.imageErr, r.jobsErr, err)
	return inventoryRow{"watertown", r.tier, orDash(r.jobs.Arch), unknown(selected), unknown(disk), observed, status, err != nil}, err
}

func (r runtimeRow) details(out io.Writer) {
	host := "watershop"
	if r.tier == "cloud" {
		host = "cloud via watershop"
	}
	fmt.Fprintf(out, "\n%s (%s)\n", r.tier, host)
	for _, detail := range r.image.details {
		if !strings.HasSuffix(detail, " unobserved - -") {
			fmt.Fprintln(out, " ", detail)
		}
	}
	r.jobs.details(out)
	fmt.Fprintln(out, " ", r.promotion())
}

func (r runtimeRow) promotion() string {
	switch r.tier {
	case "staging":
		next := "blocked: no verified staging digest"
		if r.image.selected == "" || r.imageErr != nil || r.jobsErr != nil {
			next = "source unknown"
		} else if r.image.digest != "" {
			next = "candidate " + r.image.running + "; configuration unchanged"
		}
		return "Promote to production: " + next
	case "selfmon":
		return "Automatic native updates, independent of staging promotion."
	case "production":
		return "Receives staging promotions on Watershop only."
	case "cloud":
		return "Separate native production channel; no promotion via deploy."
	}
	return "Promotion path unknown."
}

func (r jobReport) details(out io.Writer) {
	if r.Package != "" {
		fmt.Fprintf(out, "  Native package: %s; /usr/bin/pond: %s\n", r.Package, r.Binary)
	}
	for _, j := range r.Jobs {
		state, _ := j.state()
		fmt.Fprintf(out, "  %s: %s; observed build %s\n", j.Name, state, unknown(strings.Join(j.Versions, ", ")))
		if j.Error != "" {
			fmt.Fprintf(out, "    %s\n", j.Error)
			continue
		}
		fmt.Fprintf(out, "    Start: %s; end: %s\n", unknown(j.Start), unknown(j.End))
		fmt.Fprintf(out, "    Last success (UTC): %s; next (UTC): %s\n", unknown(j.LastOK), unknown(j.Next))
		fmt.Fprintf(out, "    On disk: %s  sha256:%s\n", j.File, j.SHA256)
	}
}
