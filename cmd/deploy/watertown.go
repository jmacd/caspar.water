package main

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

//go:embed watertown.sh
var imageProbe string

var (
	digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	imageVersion  = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
)

type imageReport struct {
	selected, running, digest, status, cached string
	details                                   []string
}

func inspectImage(tier string) (imageReport, error) {
	data, err := remote("watershop", 30*time.Second, strings.NewReader(imageProbe), "bash", "-s", "--", tier)
	if err != nil {
		return imageReport{}, err
	}
	return parseImageReport(tier, string(data))
}

func parseImageReport(tier, text string) (imageReport, error) {
	var r imageReport
	suffix := "-staging"
	if tier == "production" {
		suffix = "-prod"
	}
	var failed []error
	var versions []string
	seen := make(map[string]string)
	jobs := 0
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		switch {
		case len(f) == 2 && f[0] == "selected" && r.selected == "":
			r.selected = f[1]
		case len(f) == 3 && f[0] == "cache" && digestPattern.MatchString(f[1]) && imageVersion.MatchString(f[2]):
			r.cached = f[2]
			r.status = "cached " + f[2] + " only"
		case len(f) == 4 && strings.HasSuffix(f[0], suffix):
			jobs++
			switch f[1] {
			case "success":
			case "running", "starting", "unobserved":
				r.status = "incomplete"
			case "failed":
				failed = append(failed, fmt.Errorf("%s last run failed", f[0]))
			default:
				return r, fmt.Errorf("invalid run state %q", f[1])
			}
			if f[2] == "-" && f[3] == "-" && f[1] != "success" && f[1] != "running" {
				break
			}
			if !digestPattern.MatchString(f[2]) || !imageVersion.MatchString(f[3]) {
				return r, fmt.Errorf("invalid image identity for %s", f[0])
			}
			if version, ok := seen[f[2]]; !ok {
				seen[f[2]] = f[3]
				versions = append(versions, f[3])
			} else if version != f[3] {
				return r, fmt.Errorf("inconsistent versions for %s", f[2])
			}
		default:
			return r, fmt.Errorf("invalid Watertown report line %q", line)
		}
		r.details = append(r.details, strings.TrimSpace(line))
	}
	if jobs == 0 || r.selected == "" {
		return r, errors.New("incomplete Watertown report")
	}
	r.running = orDash(strings.Join(versions, ","))
	switch {
	case len(failed) > 0:
		r.status = "run failed"
	case len(seen) > 1:
		r.status = "mixed builds"
	case r.status == "" && len(seen) == 1:
		for digest := range seen {
			r.digest = digest
		}
		r.status = "last run OK"
		if digestPattern.MatchString(r.selected) && r.selected != r.digest {
			r.status = "promotion pending"
		}
	}
	return r, errors.Join(failed...)
}

func promoteImage(out io.Writer) error {
	r, err := inspectImage("staging")
	if err != nil {
		return err
	}
	if r.digest == "" {
		return fmt.Errorf("staging: %s; wait for all staging jobs to succeed on one build", r.status)
	}
	_, err = remote("watershop", 5*time.Minute, nil,
		"~/watertown/config/scripts/pond.sh", "site-prod", "--pin-production", r.digest)
	if err != nil {
		return fmt.Errorf("pinning Watershop production to %s: %w", r.digest, err)
	}
	fmt.Fprintf(out, "watertown staging -> production: pinned %s (%s) for the next runs\n", r.running, r.digest)
	return nil
}
