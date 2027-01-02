package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

var watershopRoles = []string{"staging", "production", "selfmon"}

func (o reportOptions) runtimeTargets(only string) []string {
	if o.planService == "watertown" && slices.Contains(watershopRoles, only) {
		return watershopRoles
	}
	if only != "" {
		if validPlanTarget("watertown", only) {
			return []string{only}
		}
		return nil
	}
	if o.status {
		return slices.Concat(watershopRoles, []string{"cloud"})
	}
	return []string{"staging", "production"}
}

func validPlanTarget(service, instance string) bool {
	switch service {
	case "collector":
		for _, station := range stations {
			if station.name == instance {
				return true
			}
		}
	case "watertown":
		return instance == "cloud" || slices.Contains(watershopRoles, instance)
	}
	return false
}

type planFile struct {
	fileCheck
	users []string
}

// A preview covers one host. Watershop's job lists can refer to the same
// physical script or unit, so keep its consumers together in the output.
func planFiles(checks []fileCheck) []planFile {
	var files []planFile
	seen := make(map[string]int)
	for _, c := range checks {
		if i, ok := seen[c.file]; ok && c.file != "-" {
			f := &files[i]
			f.users = append(f.users, c.instance)
			if f.result == "unknown" || c.result == "unknown" {
				f.result = "unknown"
				f.err = errors.Join(f.err, c.err)
			} else if f.host != c.host || f.git != c.git || f.tf != c.tf {
				f.result = "unknown"
				f.err = errors.New("inconsistent checksums for a shared file; inspect again")
			}
			continue
		}
		seen[c.file] = len(files)
		files = append(files, planFile{c, []string{c.instance}})
	}
	return files
}

func (b configBaseline) preview(out io.Writer, service, instance string, checks []fileCheck) error {
	if len(checks) == 0 {
		return errors.New("no files to preview")
	}
	color := terminalColors(out)
	files := planFiles(checks)
	var rows []string
	var failures []error
	rendered := 0
	for _, f := range files {
		if f.git == "-" && f.tf != "-" {
			rendered++
		}
		if f.result == "match" {
			continue
		}
		users := strings.Join(f.users, ", ")
		var action string
		switch {
		case f.result == "unknown":
			action = color.paint("1;31", "unknown")
			failures = append(failures, fmt.Errorf("%s/%s: %w", users, f.file, f.err))
		case f.tf != "-" && f.tf != f.host:
			action = color.paint("1;31", "state drift")
			failures = append(failures, fmt.Errorf("%s/%s: host differs from local Terraform state", users, f.file))
		case !slices.Contains(f.users, instance):
			action = color.paint("33", "outside target")
		case len(f.users) > 1:
			action = color.paint("33", "shared change")
		default:
			action = color.paint("33", "change")
		}
		rows = append(rows, fmt.Sprintf("%s\t%s\t%.8s\t%.8s\t%.8s\t%s", f.file, users, f.host, f.git, f.tf, action))
	}
	if _, err := fmt.Fprintf(out, "Read-only file preview: %s %s at %.12s\n", service, instance, b.head); err != nil {
		return err
	}
	if len(rows) > 0 {
		if err := printTable(out, color, "File\tUsed by\tHost\tGit\tTF state\tResult", rows); err != nil {
			return err
		}
	} else if _, err := fmt.Fprintln(out, color.paint("32", "No differences in the files checked.")); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(out, "Files checked: %d. Compared with local TF state only: %d (not re-rendered).\n", len(files), rendered); err != nil {
		return err
	}
	if slices.Contains(watershopRoles, instance) {
		if _, err := fmt.Fprintln(out, color.paint("33", "Watershop uploads shared files. A staging or Selfmon apply can affect production.")); err != nil {
			return err
		}
	}
	return errors.Join(failures...)
}
