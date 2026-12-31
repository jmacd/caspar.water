package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

//go:embed install.sh
var installer string

const watermonRepo = "ghcr.io/jmacd/caspar.water/watermon-deb"

var revision = regexp.MustCompile(`^[0-9a-f]{40}$`)

type watermonRelease struct {
	version, source, sparkplug string
}

func (o observation) release(t target) (watermonRelease, error) {
	if _, err := o.status(t); err != nil {
		return watermonRelease{}, err
	}
	if o.kind != "package" || !releaseVersion.MatchString(o.running) ||
		!revision.MatchString(o.source) || !revision.MatchString(o.sparkplug) {
		return watermonRelease{}, errors.New("need a running Watermon package with both source revisions")
	}
	return watermonRelease{o.running, o.source, o.sparkplug}, nil
}

func collectorRoute(mode, name, version string) (from, to station, err error) {
	if mode == "install" && name == stations[0].name && releaseVersion.MatchString(version) {
		return station{}, stations[0], nil
	}
	if mode == "promote" && version == "" {
		for i, s := range stations[:len(stations)-1] {
			if s.name == name {
				return s, stations[i+1], nil
			}
		}
	}
	return station{}, station{}, errors.New("install an explicit release on septicstation or promote from septicstation or pumphouse")
}

func deployCollector(out io.Writer, targets map[string]target, mode, name, version string) error {
	from, to, err := collectorRoute(mode, name, version)
	if err != nil {
		return err
	}
	want := watermonRelease{version: version}
	if mode == "promote" {
		live, err := inspect(from.host)
		if err != nil {
			return fmt.Errorf("%s: %w", from.name, err)
		}
		want, err = live.release(targets[from.key])
		if err != nil {
			return fmt.Errorf("%s: %w", from.name, err)
		}
	}
	t := targets[to.key]
	if t.Version != "" && t.Version != want.version {
		return fmt.Errorf("%s pinned to %s in terraform/collectors.yaml; refusing %s", to.name, t.Version, want.version)
	}
	live, err := inspect(to.host)
	if err != nil {
		return fmt.Errorf("%s: %w", to.name, err)
	}
	if _, err := live.status(t); err != nil {
		return fmt.Errorf("%s: %w", to.name, err)
	}
	previous := "standalone"
	if live.kind == "package" {
		current, err := live.release(t)
		if err != nil {
			return fmt.Errorf("%s: %w", to.name, err)
		}
		if current.version == want.version {
			if mode == "promote" && current != want {
				return fmt.Errorf("%s: same version but different source revisions", to.name)
			}
			fmt.Fprintf(out, "%s already running %s\n", to.name, want.version)
			return nil
		}
		previous = current.version
	} else if live.installed != "-" {
		return fmt.Errorf("%s: reconcile inactive package %s before adoption", to.name, live.installed)
	}
	fmt.Fprintf(out, "%s: installing watermon %s (%s), replacing %s\n", to.name, want.version, t.Architecture, live.running)
	if err := installPackage(out, to, t.Architecture, previous, want); err != nil {
		return fmt.Errorf("%s: %w", to.name, err)
	}
	fmt.Fprintf(out, "%s running watermon %s\n", to.name, want.version)
	return nil
}

// One publication contains all architectures. Match both revisions from the
// source station before selecting the destination architecture's blob.
func watermonLayer(data []byte, want watermonRelease, arch string) (watermonRelease, string, error) {
	var manifest struct {
		Annotations map[string]string
		Layers      []struct {
			MediaType, Digest string
			Annotations       map[string]string
		}
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return watermonRelease{}, "", err
	}
	a := manifest.Annotations
	got := watermonRelease{a["org.opencontainers.image.version"], a["org.opencontainers.image.revision"], a["us.casparwater.sparkplug.revision"]}
	if got.version != want.version || !revision.MatchString(got.source) || !revision.MatchString(got.sparkplug) ||
		(want.source != "" && got != want) {
		return got, "", fmt.Errorf("Watermon %s: manifest version or source revisions do not match", want.version)
	}
	filename := "watermon_" + want.version + "_" + arch + ".deb"
	var digest string
	for _, layer := range manifest.Layers {
		if layer.Annotations["org.opencontainers.image.title"] == filename {
			if digest != "" || layer.MediaType != "application/vnd.debian.binary-package" || !digestPattern.MatchString(layer.Digest) {
				return got, "", fmt.Errorf("invalid or duplicate layer for %s", filename)
			}
			digest = layer.Digest
		}
	}
	if digest == "" {
		return got, "", fmt.Errorf("missing %s in Watermon release", filename)
	}
	return got, digest, nil
}

func installPackage(out io.Writer, to station, arch, previous string, want watermonRelease) (err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	manifest, err := output(ctx, exec.CommandContext(ctx, "oras", "manifest", "fetch", watermonRepo+":"+want.version))
	if err != nil {
		return fmt.Errorf("fetching Watermon %s: %w", want.version, err)
	}
	release, digest, err := watermonLayer(manifest, want, arch)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "deploy-watermon-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	path := filepath.Join(dir, "watermon.deb")
	if _, err := output(ctx, exec.CommandContext(ctx, "oras", "blob", "fetch", "--output", path, watermonRepo+"@"+digest)); err != nil {
		return fmt.Errorf("fetching %s: %w", digest, err)
	}
	deb, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, deb.Close()) }()

	// Keep stdin exclusively for the binary transfer. Only the embedded shell
	// program needs quoting; all parameters have fixed or validated alphabets.
	script := "'" + strings.ReplaceAll(installer, "'", `'\''`) + "'"
	args := []string{"bash", "-c", script, "deploy", to.name, arch, previous, release.version, release.source, release.sparkplug, digest[7:]}
	if to.host == "watershop" {
		args = append([]string{"sudo", "-n"}, args...)
	}
	cmd := ssh(ctx, to.host, deb, args...)
	cmd.Stdout, cmd.Stderr = out, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("installation failed; check deploy status %s: %w", to.name, errors.Join(err, ctx.Err()))
	}
	return nil
}
