// Command wat-cutover-billing previews billing evidence or builds an isolated
// review copy for the one-time evidence migration.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/jmacd/caspar.water/cmd/internal/wat"
)

func run() error {
	config := flag.String("config", "wat.yaml", "prepared workspace configuration (read only)")
	candidate := flag.String("candidate", "", "create and verify a review copy in a NEW directory (never changes the source)")
	verify := flag.String("verify-copy", "", "verify an existing unchanged candidate against the source, without writing")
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
	var report string
	switch {
	case *candidate != "" && *verify != "":
		return fmt.Errorf("choose either --candidate or --verify-copy")
	case *candidate != "":
		report, err = books.ReviewEvidenceCopy(*candidate, true)
	case *verify != "":
		report, err = books.ReviewEvidenceCopy(*verify, false)
	default:
		report, err = books.PreviewBillingEvidenceCutover()
	}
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
