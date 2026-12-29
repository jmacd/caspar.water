// Command deploy reports the collector fleet and checks local deployment state.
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

// Only these fixed SSH destinations can receive the embedded probe.
var stations = []struct{ name, host string }{
	{"pumphouse", "root@pumphouse"},
	{"septicstation", "root@septicplaystation"},
	{"watershop", "watershop"},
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
		t, ok := targets[station.name]
		if !ok {
			return nil, fmt.Errorf("collectors.yaml: missing %s", station.name)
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
	if len(args) > 0 && (args[0] == "status" || args[0] == "doctor") {
		mode, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("deploy", flag.ContinueOnError)
	local := flags.Bool("local", false, "skip all network checks")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: deploy [--local]\n       deploy status [--local] [pumphouse|septicstation|watershop]\n       deploy doctor [--local]\nRead-only: inspect collectors or deployment prerequisites.")
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() > 1 || (mode != "status" && flags.NArg() > 0) {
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
	targets, err := inventory(root)
	if err != nil {
		return err
	}
	if name := flags.Arg(0); name != "" {
		if _, ok := targets[name]; !ok {
			return fmt.Errorf("unknown station %q", name)
		}
	}
	return report(out, targets, flags.Arg(0), mode == "status", *local)
}

func report(out io.Writer, targets map[string]target, only string, details, local bool) error {
	type row struct {
		name, host string
		live       observation
		err        error
	}
	var rows []*row
	var wg sync.WaitGroup
	for _, station := range stations {
		if only != "" && only != station.name {
			continue
		}
		r := &row{name: station.name, host: station.host}
		rows = append(rows, r)
		if !local {
			wg.Go(func() { r.live, r.err = inspect(r.host) })
		}
	}
	latest := "not checked"
	var failures []error
	if !local {
		var err error
		latest, err = latestRelease()
		if err != nil {
			latest = "unknown"
			failures = append(failures, fmt.Errorf("latest release: %w", err))
		}
	}
	wg.Wait()
	table := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "Station\tDebian\tRunning\tPackage\tDesired\tLatest\tStatus")
	for _, r := range rows {
		t := targets[r.name]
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
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.name, arch, running, installed, orDash(t.Version), latest, state)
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
			if targets[r.name].Version == "" {
				fmt.Fprintln(out, "  No package selected in terraform/collectors.yaml.")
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
