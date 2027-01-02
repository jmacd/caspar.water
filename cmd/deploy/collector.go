package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

//go:embed collector.sh
var probe string

type observation struct {
	arch, service, path, kind, running string
	installed, packageArch             string
	source, sparkplug                  string
	started, config                    string
	units                              []string
}

func inspect(host string) (observation, error) {
	return inspectStation(host, "", reportOptions{})
}

func inspectStation(host, name string, opts reportOptions) (observation, error) {
	command := []string{"bash", "-s"}
	if name != "" {
		command = append(command, "--", name)
	}
	command = append(command, opts.probeArgs()...)
	data, err := remote(host, 20*time.Second, strings.NewReader(probe), command...)
	if err != nil {
		return observation{}, err
	}
	if opts.baseline != nil {
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		if opts.verbose && len(lines) < 2 {
			return observation{}, errors.New("missing collector service checksum")
		}
		return observation{config: lines[0], units: lines[1:]}, nil
	}
	return parseObservation(string(data))
}

func (o observation) promotion(from station, targets map[string]target) string {
	if from == stations[len(stations)-1] {
		return "End of the collector promotion chain."
	}
	_, to, err := collectorRoute("promote", from.name, "")
	if err != nil {
		return err.Error()
	}
	prefix := "Promote to " + to.name + ": "
	if o.service == "" {
		return prefix + "source unknown"
	}
	release, err := o.release(targets[from.key])
	if err != nil {
		return prefix + "blocked: " + err.Error()
	}
	t := targets[to.key]
	if t.Version != "" && t.Version != release.version {
		return prefix + "blocked: destination pinned to " + t.Version
	}
	return fmt.Sprintf("%scandidate %s (%s); configuration unchanged", prefix, release.version, t.Architecture)
}

// SSH joins command arguments into shell text. Use only fixed commands and
// validated identifiers; send probes and package bytes on stdin.
func remote(host string, timeout time.Duration, stdin io.Reader, command ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return output(ctx, ssh(ctx, host, stdin, command...))
}

func sshArgs(host string) []string {
	return []string{"-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=6",
		"-o", "StrictHostKeyChecking=yes", "-o", "UpdateHostKeys=no", "-o", "ClearAllForwardings=yes",
		"-o", "ForwardAgent=no", host}
}

func ssh(ctx context.Context, host string, stdin io.Reader, command ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "ssh", append(sshArgs(host), command...)...)
	cmd.Stdin = stdin
	return cmd
}

func output(ctx context.Context, cmd *exec.Cmd) ([]byte, error) {
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if exit, ok := err.(*exec.ExitError); ok {
		// Exclude login banners; keep the final diagnostic.
		lines := strings.Split(strings.TrimSpace(string(exit.Stderr)), "\n")
		if last := lines[len(lines)-1]; last != "" {
			return nil, fmt.Errorf("%s: %w: %q", cmd.Args[0], err, last)
		}
	}
	return data, err
}

func parseObservation(text string) (observation, error) {
	fields := make(map[string]string)
	for line := range strings.Lines(text) {
		key, value, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "=")
		if !ok || fields[key] != "" || value == "" || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return observation{}, fmt.Errorf("invalid or duplicate collector field %q", key)
		}
		fields[key] = value
	}
	if fields["Debian"] == "" || fields["LoadState"] != "loaded" || fields["ActiveState"] == "" || fields["SubState"] == "" {
		return observation{}, fmt.Errorf("incomplete station report or collector.service not loaded (%q)", fields["LoadState"])
	}
	o := observation{
		arch: fields["Debian"], service: fields["ActiveState"] + "/" + fields["SubState"],
		path: orDash(fields["Path"]), kind: fields["Kind"], running: "-", installed: "-",
		started: fields["Started"], config: fields["Config"],
	}
	if pkg := fields["Package"]; pkg != "" {
		p := strings.Split(pkg, "|")
		if len(p) != 6 || p[0] != "watermon" {
			return observation{}, errors.New("invalid Watermon package record")
		}
		switch p[1] {
		case "installed":
			if p[2] == "" || p[3] == "" {
				return observation{}, errors.New("incomplete installed package record")
			}
			o.packageArch, o.installed, o.source, o.sparkplug = p[2], p[3], p[4], p[5]
		case "config-files", "not-installed":
		default:
			return observation{}, fmt.Errorf("Watermon package state: %s", p[1])
		}
	}
	if o.service == "active/running" {
		version, ok := strings.CutPrefix(fields["Version"], "watermon version ")
		if !ok || version == "" || o.path == "-" || (o.kind != "package" && o.kind != "standalone") {
			return observation{}, errors.New("missing or invalid running Watermon identity")
		}
		o.running = version
	}
	return o, nil
}

func (o observation) status(t target) (string, error) {
	switch {
	case o.service != "active/running":
		return o.service, fmt.Errorf("collector.service is %s", o.service)
	case o.arch != t.Architecture || (o.packageArch != "" && o.packageArch != o.arch):
		return "arch mismatch", fmt.Errorf("desired %s, Debian %s, package %s", t.Architecture, o.arch, orDash(o.packageArch))
	case o.kind == "package" && o.running != o.installed:
		return "version mismatch", fmt.Errorf("running %s, installed %s", o.running, o.installed)
	case t.Version == "":
		return o.kind + ", unpinned", nil
	case o.installed != t.Version:
		return "update pending", nil
	case o.kind != "package":
		return "package inactive", nil
	default:
		return "current", nil
	}
}
