// Local staging only: the two Watertown commands have different host roots.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jmacd/caspar.water/cmd/internal/wat"
)

const site = "site/finances/"

func main() {
	binary := flag.String("pond", "watertown/target/debug/pond", "Watertown executable")
	port := flag.Int("port", 8810, "local port")
	sample := flag.Bool("sample", false, "use illustrative data only")
	build := flag.Bool("build-only", false, "verify a complete build without serving")
	flag.Parse()
	pond, err := filepath.Abs(*binary)
	if err != nil {
		log.Fatal(err)
	}
	if err := preview(pond, *sample, *build, *port); err != nil {
		log.Fatal(err)
	}
}

func projection(pond string, sample bool) ([]byte, error) {
	if sample {
		cmd := exec.Command(pond, "cat", "-d", site+"sample", "--hostmount", "/fixture=host+sql-derived-table:///sample.yaml",
			"host+file:///fixture", "--format=csv", "--sql", "SELECT * FROM source")
		cmd.Stderr = os.Stderr
		return cmd.Output()
	}
	cfg, err := wat.LoadConfig("wat/wat.yaml")
	if err != nil {
		return nil, err
	}
	books, err := wat.OpenPrepared(cfg)
	if err != nil {
		return nil, err
	}
	return books.QueryFinances(pond, site+"private.yaml", []string{"408.1", "615", "640", "650.1", "650.2", "684"})
}

func preview(pond string, sample, buildOnly bool, port int) (err error) {
	// Keep deferred cleanup active if the operator interrupts either stage.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	data, err := projection(pond, sample)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	root, err := os.MkdirTemp("", "wat-finances-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(root)) }()
	input := filepath.Join(root, "input")
	if err := os.MkdirAll(filepath.Join(input, "accounts"), 0700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(input, "summary.csv"), data, 0600); err != nil {
		return err
	}
	accounts, err := filepath.Glob(site + "accounts/*.md")
	if err != nil {
		return err
	}
	for _, src := range append(accounts, site+"site.yaml", site+"figures.yaml", site+"index.md", site+"statement.md", site+"balance-sheet.md", site+"billing.md", site+"finance.css", site+"sidebar.md") {
		body, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(input, src[len(site):]), body, 0600); err != nil {
			return err
		}
	}
	www := filepath.Join(root, "www")
	cmd := exec.CommandContext(ctx, pond, "run", "-d", input, "--hostmount", "/figures=host+sql-derived-table:///figures.yaml",
		"host+sitegen:///site.yaml", "--", "build", filepath.Join(www, "finances"), "--strict")
	cmd.Dir, cmd.Stderr, cmd.Stdout = input, os.Stderr, os.Stdout
	badge := "Local draft - not approved for publication"
	if sample {
		badge = "Illustrative data"
	}
	cmd.Env = []string{"FINANCE_BADGE=" + badge}
	if err := cmd.Run(); err != nil {
		return err
	}
	if buildOnly {
		return nil
	}
	files := http.FileServer(http.Dir(www))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self' 'unsafe-inline'; img-src 'self' data:")
		files.ServeHTTP(w, r)
	})
	server := http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", port), Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	cancelShutdown := context.AfterFunc(ctx, func() {
		if err := server.Close(); err != nil {
			log.Printf("stop finance preview: %v", err)
		}
	})
	defer cancelShutdown()
	fmt.Printf("Preview: http://%s/finances/ (Ctrl-C to stop)\n", server.Addr)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
