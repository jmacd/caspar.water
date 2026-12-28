package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/jmacd/caspar.water/cmd/internal/wat2"
	"github.com/rivo/tview"
	"github.com/spf13/cobra"
)

func command(runEditor func(*tview.Application) error) *cobra.Command {
	var workspace, operator, asOf string
	var accept, manual, post, all bool
	root := &cobra.Command{
		Use: "wat2", Short: "Open the bookkeeping terminal with --workspace DIR",
		Args:         cobra.NoArgs,
		SilenceUsage: true, SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&workspace, "workspace", "", "explicit path to the Wat v2 books (required)")
	init := &cobra.Command{
		Use: "init", Short: "Create fresh books in a new or empty directory", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := wat2.Init(workspace, operator); err != nil {
				return err
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "Created Wat v2 books:", workspace)
			return err
		},
	}
	init.Flags().StringVar(&operator, "operator", "", "declare the treatment operator's payee name")

	withBooks := func(run func(*wat2.Books, []string) (string, error)) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, args []string) (err error) {
			books, err := wat2.Open(workspace)
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, books.Close()) }()
			text, err := run(books, args)
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), text)
			return err
		}
	}
	root.RunE = withBooks(func(b *wat2.Books, _ []string) (string, error) {
		return "", b.Terminal(runEditor)
	})
	inbox := &cobra.Command{
		Use: "inbox", Short: "List journal files, PDFs and their review status", Args: cobra.NoArgs,
		RunE: withBooks(func(b *wat2.Books, _ []string) (string, error) { return b.ListInbox() }),
	}
	file := &cobra.Command{
		Use: "accept DOC-ID", Short: "Preview a historical journal or invoice PDF", Args: cobra.ExactArgs(1),
		RunE: withBooks(func(b *wat2.Books, args []string) (string, error) {
			return b.Accept(args[0], manual, accept)
		}),
	}
	file.Flags().BoolVar(&accept, "apply", false, "preserve the original and stage it for review")
	file.Flags().BoolVar(&manual, "manual", false, "keep this PDF for manual transcription without extracting text")
	inbox.AddCommand(file)
	month := &cobra.Command{
		Use: "month YYYY-MM", Short: "List historical exceptions, invoices and unassigned drafts", Args: cobra.ExactArgs(1),
		RunE: withBooks(func(b *wat2.Books, args []string) (string, error) { return b.Month(args[0], all) }),
	}
	month.Flags().BoolVar(&all, "all", false, "also list unchanged historical transactions")
	history := &cobra.Command{Use: "history", Short: "Reconstruct historical books separately from posted invoices"}
	var opt wat2.HistoryOptions
	review := &cobra.Command{
		Use: "review ENTRY-ID", Short: "Inspect an original entry or preview evidence and service timing", Args: cobra.ExactArgs(1),
		RunE: withBooks(func(b *wat2.Books, args []string) (string, error) {
			return b.ReviewHistory(args[0], opt)
		}),
	}
	review.Flags().StringVar(&opt.PDF, "pdf", "", "supporting PDF document ID from the inbox")
	review.Flags().StringVar(&opt.Paper, "paper", "", "paper evidence locator")
	review.Flags().StringVar(&opt.Month, "service-month", "", "confirmed service month YYYY-MM")
	review.Flags().BoolVar(&opt.Apply, "apply", false, "save this historical review without changing the original")
	history.AddCommand(review, &cobra.Command{
		Use: "journal", Short: "Print the reconstructed hledger journal with reviewed adjustments", Args: cobra.NoArgs,
		RunE: withBooks(func(b *wat2.Books, _ []string) (string, error) { return b.HistoryJournal() }),
	})
	invoice := &cobra.Command{Use: "invoice", Short: "Review and post a vendor invoice"}
	invoice.AddCommand(&cobra.Command{
		Use: "paper LOCATOR", Short: "Transcribe a paper invoice in the transaction editor", Args: cobra.ExactArgs(1),
		RunE: withBooks(func(b *wat2.Books, args []string) (string, error) { return b.ReviewPaper(args[0], runEditor) }),
	}, &cobra.Command{
		Use: "review INV-ID", Short: "Edit a draft or inspect the posted entry", Args: cobra.ExactArgs(1),
		RunE: withBooks(func(b *wat2.Books, args []string) (string, error) { return b.Review(args[0], runEditor) }),
	})
	record := &cobra.Command{
		Use: "post INV-ID", Short: "Preview the reviewed payable and expense postings", Args: cobra.ExactArgs(1),
		RunE: withBooks(func(b *wat2.Books, args []string) (string, error) { return b.Post(args[0], post) }),
	}
	record.Flags().BoolVar(&post, "apply", false, "validate the current books and record the reviewed invoice")
	invoice.AddCommand(record)
	payables := &cobra.Command{
		Use: "payables", Short: "Explain open 231 items and Class D expense contributions", Args: cobra.NoArgs,
		RunE: withBooks(func(b *wat2.Books, _ []string) (string, error) { return b.Payables(asOf) }),
	}
	payables.Flags().StringVar(&asOf, "as-of", "", "inclusive recognition date YYYY-MM-DD (required)")
	check := &cobra.Command{
		Use: "check", Short: "Verify invoice evidence and strict hledger checks; refresh the master", Args: cobra.NoArgs,
		RunE: withBooks(func(b *wat2.Books, _ []string) (string, error) { return b.Check() }),
	}
	root.AddCommand(init, inbox, month, history, invoice, payables, check)
	return root
}

func main() {
	if err := command((*tview.Application).Run).Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "wat2:", err)
		os.Exit(1)
	}
}
