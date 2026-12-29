package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"
)

// These are markers, not an exhaustive list of every resource. In particular
// a collector-only Watershop state cannot stand in for the pond deployment.
var markers = []struct {
	root string
	want []string
}{
	{"cloud", []string{"linode_instance.debian12-us-west", "null_resource.site_runtime", "null_resource.analytics_runtime"}},
	{"watershop", []string{"null_resource.collector", "null_resource.watershop"}},
	{"pumphouse", []string{`null_resource.binary["collector"]`, `null_resource.binary["edgemon"]`, "null_resource.start_services"}},
	{"septicstation", []string{`null_resource.binary["collector"]`, "null_resource.start_services"}},
	{"azure", []string{"azurerm_storage_account.backups", "azurerm_storage_container.analytics"}},
	{"email", []string{"azurerm_communication_service.reports"}},
}

func doctor(root string, out io.Writer, local bool) error {
	fmt.Fprintln(out, "Checkout:", root)
	table := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(table, "Check\tResult")
	problems := 0
	check := func(name, success string, err error) {
		if err != nil {
			problems++
			fmt.Fprintf(table, "%s\t%s\n", name, err)
			return
		}
		fmt.Fprintf(table, "%s\t%s\n", name, success)
	}
	if filepath.Base(root) != deploymentCheckout {
		check("Deployment checkout", "", fmt.Errorf("use %s", deploymentCheckout))
	}
	_, err := inventory(root)
	check("Collector inventory", "valid", err)
	for _, m := range markers {
		path := filepath.Join(root, "terraform", "station", m.root, "terraform.tfstate")
		check(m.root+" state", "expected resources present", checkState(path, m.want))
	}
	if local {
		fmt.Fprintln(table, "Linode API\tnot checked (--local)")
	} else {
		check("Linode API", "can read Linodes and Domains", checkLinode(os.Getenv("TF_VAR_li_token")))
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if problems > 0 {
		return fmt.Errorf("%d deployment checks need attention", problems)
	}
	return nil
}

func checkLinode(token string) error {
	if token == "" {
		return errors.New("export TF_VAR_li_token to check access")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, resource := range []string{"linode/instances", "domains"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.linode.com/v4/"+resource, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		closeErr := res.Body.Close()
		if res.StatusCode == http.StatusUnauthorized {
			return errors.New("TF_VAR_li_token rejected (401); check expiration")
		}
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: HTTP %d", resource, res.StatusCode)
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func checkState(path string, want []string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("missing terraform.tfstate")
	}
	if err != nil {
		return err
	}
	// Decode addresses only. State attributes and outputs can contain secrets.
	var state struct {
		Version   int
		Resources []struct {
			Mode, Type, Name string
			Instances        []struct {
				Key             any `json:"index_key"`
				Status, Deposed string
			}
		}
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return fmt.Errorf("invalid terraform.tfstate: %w", err)
	}
	if state.Version != 4 {
		return fmt.Errorf("unsupported Terraform state format %d", state.Version)
	}
	found := make(map[string]bool)
	for _, r := range state.Resources {
		if r.Mode != "managed" {
			continue
		}
		for _, instance := range r.Instances {
			if instance.Deposed != "" || instance.Status == "tainted" {
				continue
			}
			addr := r.Type + "." + r.Name
			found[addr] = true
			if key, ok := instance.Key.(string); ok {
				found[fmt.Sprintf("%s[%q]", addr, key)] = true
			}
		}
	}
	var missing []string
	for _, addr := range want {
		if !found[addr] {
			missing = append(missing, addr)
		}
	}
	if len(missing) > 0 {
		return errors.New("missing active state for " + strings.Join(missing, ", "))
	}
	return nil
}
