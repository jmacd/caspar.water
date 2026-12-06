// Command wat-cutover-billing prints proposed evidence annotations for verified
// pre-cutover billing periods. Keep this one-time helper outside the Wat CLI.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/jmacd/caspar.water/cmd/internal/wat"
)

func run() error {
	config := flag.String("config", "wat.yaml", "prepared workspace configuration (read only)")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected argument %q; use --config PATH", flag.Arg(0))
	}
	cfg, err := wat.LoadConfig(*config)
	if err != nil {
		return err
	}
	books, err := wat.OpenPrepared(cfg)
	if err != nil {
		return err
	}
	report, err := books.PreviewBillingEvidenceCutover()
	if err != nil {
		return err
	}
	_, err = fmt.Fprint(os.Stdout, report)
	return err
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "wat-cutover-billing:", err)
		os.Exit(1)
	}
}
