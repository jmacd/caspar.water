// Command deploy inspects and promotes collector and Watertown releases.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"text/tabwriter"

	"gopkg.in/yaml.v3"
)

const deploymentCheckout = "caspar.water4"

type station struct{ name, key, host string }

// Promotion order. The gateway is the receiver on Watershop.
var stations = []station{
	{"septicstation", "septicstation", "root@septicplaystation"},
	{"pumphouse", "pumphouse", "root@pumphouse"},
	{"gateway", "watershop", "watershop"},
}

var tiers = []string{"staging", "production"}

type target struct {
	Architecture string `yaml:"architecture"`
	Version      string `yaml:"version"`
}

var releaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+-[0-9]+$`)

func inventory(root string) (map[string]target, error) {
	data, err := os.ReadFile(filepath.Join(root, "terraform", "collectors.yaml"))
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var targets map[string]target
	if err := dec.Decode(&targets); err != nil {
		return nil, fmt.Errorf("collectors.yaml: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("collectors.yaml: expected a single YAML document")
	}
	for _, station := range stations {
		t, ok := targets[station.key]
		if !ok {
			return nil, fmt.Errorf("collectors.yaml: missing %s", station.key)
		}
		switch t.Architecture {
		case "armhf", "arm64", "amd64":
		default:
			return nil, fmt.Errorf("%s: invalid Debian architecture %q", station.name, t.Architecture)
		}
		if t.Version != "" && !releaseVersion.MatchString(t.Version) {
			return nil, fmt.Errorf("%s: invalid Watermon package version %q", station.name, t.Version)
		}
	}
	if len(targets) != len(stations) {
		return nil, errors.New("collectors.yaml: unexpected station")
	}
	return targets, nil
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "deploy:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	mode := ""
	if len(args) > 0 {
		switch args[0] {
		case "status", "doctor", "install", "promote":
			mode, args = args[0], args[1:]
		}
	}
	flags := flag.NewFlagSet("deploy", flag.ContinueOnError)
	local := flags.Bool("local", false, "skip all network checks")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), `Usage: deploy [--local]
       deploy status [--local] [septicstation|pumphouse|gateway|staging|production]
       deploy doctor [--local]
       deploy install collector septicstation <version>
       deploy promote collector <septicstation|pumphouse>
       deploy promote watertown staging

Inspection is read-only. Install activates a specific release on Septic Station.
Promotion changes the next instance after the named source.`)
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	write := mode == "promote" || mode == "install"
	if write {
		if *local {
			return errors.New("--local is for inspection only")
		}
		if (mode == "promote" && flags.NArg() != 2) || (mode == "install" && flags.NArg() != 3) {
			return errors.New("expected a service and source instance; install also requires a version; see deploy --help")
		}
		if flags.Arg(0) != "collector" && !(mode == "promote" && flags.Arg(0) == "watertown" && flags.Arg(1) == "staging") {
			return errors.New("unknown service or promotion source; see deploy --help")
		}
	} else if flags.NArg() > 1 || (mode != "status" && flags.NArg() > 0) {
		return errors.New("unexpected arguments; see deploy --help")
	}
	path, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return fmt.Errorf("locating the Caspar Water checkout: %w", err)
	}
	root := strings.TrimSpace(string(path))
	if !*local && filepath.Base(root) != deploymentCheckout {
		return fmt.Errorf("use %s for live checks, or --local to inspect %s", deploymentCheckout, root)
	}
	if mode == "doctor" {
		return doctor(root, out, *local)
	}
	if write && flags.Arg(0) == "watertown" {
		return promoteImage(out)
	}
	targets, err := inventory(root)
	if err != nil {
		return err
	}
	if write {
		return deployCollector(out, targets, mode, flags.Arg(1), flags.Arg(2))
	}
	only := flags.Arg(0)
	if only == "watershop" {
		only = "gateway"
	}
	return report(out, targets, only, mode == "status", *local)
}

func report(out io.Writer, targets map[string]target, only string, details, local bool) error {
	type row struct {
		station
		live observation
		err  error
	}
	type imageRow struct {
		tier string
		live imageReport
		err  error
	}
	var rows []*row
	var images []*imageRow
	var wg sync.WaitGroup
	for _, station := range stations {
		if only != "" && only != station.name {
			continue
		}
		r := &row{station: station}
		rows = append(rows, r)
		if !local {
			wg.Go(func() { r.live, r.err = inspect(r.host) })
		}
	}
	for _, tier := range tiers {
		if only != "" && only != tier {
			continue
		}
		r := &imageRow{tier: tier}
		images = append(images, r)
		if !local {
			wg.Go(func() { r.live, r.err = inspectImage(r.tier) })
		}
	}
	if len(rows)+len(images) == 0 {
		return fmt.Errorf("unknown instance %q", only)
	}
	latest := "not checked"
	var failures []error
	if !local && len(rows) > 0 {
		var err error
		latest, err = latestRelease()
		if err != nil {
			latest = "unknown"
			failures = append(failures, fmt.Errorf("latest release: %w", err))
		}
	}
	wg.Wait()
	table := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "Service\tInstance\tArch\tRunning\tPackage\tSelected\tLatest\tStatus")
	for _, r := range rows {
		t := targets[r.key]
		arch, running, installed, state := t.Architecture, "-", "-", "local only"
		if r.err != nil {
			running, installed, state = "unknown", "unknown", "check failed"
		} else if !local {
			arch, running, installed = r.live.arch, r.live.running, r.live.installed
			state, r.err = r.live.status(t)
		}
		if r.err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", r.name, r.err))
		}
		fmt.Fprintf(table, "collector\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.name, arch, running, installed, orDash(t.Version), latest, state)
	}
	for _, r := range images {
		running, selected, status := r.live.running, r.live.selected, r.live.status
		if local {
			running, selected, status = "-", "host pin", "local only"
			if r.tier == "staging" {
				selected = "latest"
			}
		} else if r.err != nil {
			failures = append(failures, fmt.Errorf("watertown %s: %w", r.tier, r.err))
			if status == "" {
				running, selected, status = "unknown", "unknown", "check failed"
			}
		}
		if digestPattern.MatchString(selected) {
			selected = selected[:19]
		}
		fmt.Fprintf(table, "watertown\t%s\t-\t%s\t-\t%s\t-\t%s\n", r.tier, running, selected, status)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if details {
		for _, r := range rows {
			fmt.Fprintf(out, "\n%s (%s)\n", r.name, r.host)
			if r.live.service != "" {
				fmt.Fprintf(out, "  collector.service: %s\n  Executable: %s\n", r.live.service, r.live.path)
			}
			if r.live.source != "" {
				fmt.Fprintf(out, "  Installed package: caspar.water %s, Sparkplug %s\n", r.live.source, r.live.sparkplug)
			}
			if targets[r.key].Version == "" {
				fmt.Fprintln(out, "  No package selected in terraform/collectors.yaml.")
			}
		}
		for _, r := range images {
			fmt.Fprintf(out, "\n%s (watershop)\n", r.tier)
			for _, detail := range r.live.details {
				fmt.Fprintln(out, " ", detail)
			}
		}
	}
	return errors.Join(failures...)
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
