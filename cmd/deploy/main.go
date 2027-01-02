// Command deploy inspects, previews and promotes collector and Watertown releases.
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
	"slices"
	"strings"
	"sync"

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
		case "status", "doctor", "plan", "install", "promote":
			mode, args = args[0], args[1:]
		}
	}
	flags := flag.NewFlagSet("deploy", flag.ContinueOnError)
	local := flags.Bool("local", false, "skip all network checks")
	var verbose, config bool
	var ref string
	if mode == "plan" {
		flags.StringVar(&ref, "ref", "HEAD", "committed configuration to preview")
		if len(args) >= 2 && !strings.HasPrefix(args[0], "-") {
			// Also accept the documented service-first form with a trailing --ref.
			args = slices.Concat(args[2:], args[:2])
		}
	}
	if mode == "status" {
		flags.BoolVar(&config, "config", false, "compare host YAML with Git and local Terraform state")
		flags.StringVar(&ref, "ref", "", "Git revision for --config (default HEAD)")
		flags.BoolVar(&verbose, "verbose", false, "include paths, hashes and full run details")
		flags.BoolVar(&verbose, "v", false, "same as --verbose")
	}
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), `Usage: deploy [--local]
       deploy status [--local] [-v|--verbose] [instance]
       deploy status --config [-v] [--ref revision] [instance]
       deploy plan <collector|watertown> <instance> [--ref revision]
       deploy doctor [--local]
       deploy install collector septicstation <version>
       deploy promote collector <septicstation|pumphouse>
       deploy promote watertown staging

Instances: septicstation, pumphouse, gateway, staging, production, selfmon, cloud
Select an instance for job times or service uptime. Use -v for full diagnostics.
With --config, -v includes launch scripts, service units and timers.
Plan previews file differences only. It never applies changes.
Inspection is read-only. Install activates a specific release on Septic Station.
Promotion changes the next instance after the named source.`)
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if config && *local {
		return errors.New("--config compares live files; omit --local")
	}
	if mode == "plan" {
		if *local || flags.NArg() != 2 || ref == "" || !validPlanTarget(flags.Arg(0), flags.Arg(1)) {
			return errors.New("expected deploy plan <collector|watertown> <instance> [--ref revision]; see deploy --help")
		}
	} else if ref != "" && !config {
		return errors.New("--ref requires status --config")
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
	} else if mode != "plan" && (flags.NArg() > 1 || (mode != "status" && flags.NArg() > 0)) {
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
	if mode == "plan" {
		baseline, err := newConfigBaseline(root, ref)
		if err != nil {
			return err
		}
		return report(out, nil, flags.Arg(1), reportOptions{status: true, verbose: true, baseline: baseline, planService: flags.Arg(0)})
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
	opts := reportOptions{status: mode == "status", verbose: verbose, local: *local}
	if config {
		opts.baseline, err = newConfigBaseline(root, ref)
		if err != nil {
			return err
		}
	}
	return report(out, targets, only, opts)
}

type reportOptions struct {
	status, verbose, local bool
	baseline               *configBaseline
	planService            string
}

func (o reportOptions) probeArgs() []string {
	if o.baseline == nil {
		return nil
	}
	if o.verbose {
		return []string{"config", "launchers"}
	}
	return []string{"config"}
}

type stationRow struct {
	station
	live observation
	err  error
}

func report(out io.Writer, targets map[string]target, only string, opts reportOptions) error {
	var rows []*stationRow
	var runtimes []*runtimeRow
	var wg sync.WaitGroup
	configOnly := opts.baseline != nil
	for _, station := range stations {
		if only != "" && only != station.name {
			continue
		}
		r := &stationRow{station: station}
		rows = append(rows, r)
		if !opts.local {
			wg.Go(func() { r.live, r.err = inspectStation(r.host, r.name, opts) })
		}
	}
	for _, tier := range opts.runtimeTargets(only) {
		r := &runtimeRow{tier: tier}
		runtimes = append(runtimes, r)
		if !opts.local {
			wg.Go(func() { r.jobs, r.jobsErr = inspectJobs(r.tier, opts) })
			if !configOnly && (tier == "staging" || tier == "production") {
				wg.Go(func() { r.image, r.imageErr = inspectImage(r.tier) })
			}
		}
	}
	if len(rows)+len(runtimes) == 0 {
		return fmt.Errorf("unknown instance %q", only)
	}
	if configOnly {
		wg.Wait()
		checks := opts.baseline.checks(rows, runtimes)
		if opts.planService != "" {
			return opts.baseline.preview(out, opts.planService, only, checks)
		}
		return opts.baseline.compare(out, checks)
	}
	latest := "not checked"
	var failures []error
	if !opts.local && len(rows) > 0 {
		var err error
		latest, err = latestRelease()
		if err != nil {
			latest = "unknown"
			failures = append(failures, fmt.Errorf("latest release: %w", err))
		}
	}
	wg.Wait()
	var inventory []inventoryRow
	for _, r := range rows {
		t := targets[r.key]
		arch, running, installed, state := t.Architecture, "-", "-", "local only"
		if r.err != nil {
			running, installed, state = "unknown", "unknown", "check failed"
		} else if !opts.local {
			arch, running, installed = r.live.arch, r.live.running, r.live.installed
			state, r.err = r.live.status(t)
		}
		if r.err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", r.name, r.err))
		}
		inventory = append(inventory, inventoryRow{"collector", r.name, arch, orDash(t.Version), installed, running, state, r.err != nil})
	}
	for _, r := range runtimes {
		line, err := r.summary(opts.local)
		inventory = append(inventory, line)
		if err != nil {
			failures = append(failures, fmt.Errorf("watertown %s: %w", r.tier, err))
		}
	}
	color := terminalColors(out)
	if err := printInventory(out, color, inventory, latest, opts); err != nil {
		return err
	}
	if opts.status && !opts.verbose && only != "" {
		for _, r := range rows {
			if r.live.started != "" {
				fmt.Fprintln(out, "Active since:", r.live.started)
			}
			fmt.Fprintln(out, color.promotion(r.live.promotion(r.station, targets)))
		}
		for _, r := range runtimes {
			if err := r.jobs.printTable(out, color); err != nil {
				return err
			}
			fmt.Fprintln(out, color.promotion(r.promotion()))
		}
	}
	if opts.verbose {
		fmt.Fprintln(out, "\nConfig is the deployed Git revision. A file hash describes only the YAML on disk.")
		for _, r := range rows {
			fmt.Fprintf(out, "\n%s (%s)\n", r.name, r.host)
			if r.live.service != "" {
				fmt.Fprintf(out, "  collector.service: %s; active since: %s\n  Executable: %s\n", r.live.service, unknown(r.live.started), r.live.path)
				fmt.Fprintf(out, "  YAML (SHA-256): %s\n", unknown(r.live.config))
			}
			if r.live.source != "" {
				fmt.Fprintf(out, "  Installed package: caspar.water %s, Sparkplug %s\n", r.live.source, r.live.sparkplug)
			}
			if targets[r.key].Version == "" {
				fmt.Fprintln(out, "  No package selected in terraform/collectors.yaml.")
			}
			fmt.Fprintln(out, " ", r.live.promotion(r.station, targets))
		}
		for _, r := range runtimes {
			r.details(out)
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
