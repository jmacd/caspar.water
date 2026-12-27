package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/jmacd/caspar.water/cmd/internal/wat"
	"github.com/spf13/cobra"
)

func command() *cobra.Command {
	var config string
	var cfg wat.Config
	var books *wat.Books
	var statement, statementInbox, extraction string
	var quickBooksRegister string
	var statements bool
	var statementCheck bool
	var quickBooksYear int
	var quickBooksInspect bool
	var quickBooksReview bool
	root := &cobra.Command{
		Use:           "wat",
		Short:         "Water Accounting Terminal - local hledger bookkeeping",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args: func(cmd *cobra.Command, args []string) error {
			if statements {
				return cobra.MinimumNArgs(1)(cmd, args)
			}
			return cobra.NoArgs(cmd, args)
		},
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			loaded, err := wat.LoadConfig(config)
			if err != nil {
				return err
			}
			cfg = loaded
			if quickBooksRegister != "" {
				if err := cfg.SetQuickBooksRegister(quickBooksRegister); err != nil {
					return err
				}
			}
			if cmd.Name() == "config-path" || cmd.Name() == "reopen-reconciliation" || cmd.Name() == "recognition-markers" ||
				(cmd.Name() == "init" && (cmd.Parent().Name() == "account" || cmd.Parent().Name() == "payee")) {
				return nil
			}
			accountHistory := cmd.Name() == "history" && cmd.Parent() != nil && cmd.Parent().Name() == "account"
			if accountHistory || cmd.Name() == "final-assessment" || cmd.Name() == "spread" || cmd.Name() == "browse" || cmd.Name() == "uncollected" || (cmd.Parent() != nil && cmd.Parent().Name() == "billing") {
				books, err = wat.OpenPrepared(cfg)
			} else {
				books, err = wat.Open(cfg)
			}
			if err != nil {
				return err
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("statement") && cmd.Flags().Changed("statements") {
				return fmt.Errorf("use either --statement PDF or --statements PDF..., not both")
			}
			var paths []string
			if statements {
				if extraction != "" {
					return fmt.Errorf("--statement-extraction requires a single --statement PDF")
				}
				if err := checkStatementFiles(args); err != nil {
					return err
				}
				paths = args
			} else if statement != "" {
				paths = []string{statement}
			}
			if len(paths) == 0 {
				if extraction != "" || statementCheck {
					return fmt.Errorf("statement options require --statement PDF or --statements PDF...")
				}
				if statementInbox != "" {
					if err := books.ImportStatementInbox(statementInbox, cmd.ErrOrStderr()); err != nil {
						return err
					}
				}
				return wat.RunTerminal(books)
			}
			if statements && !statementCheck {
				return wat.RunStatementsTerminal(books, paths, cmd.ErrOrStderr())
			}
			for _, path := range paths {
				s, err := books.LoadStatement(path, wat.StatementOptions{Extraction: extraction}, cmd.ErrOrStderr())
				if err != nil {
					return fmt.Errorf("%s: %w", path, err)
				}
				if !statementCheck {
					return wat.RunStatementTerminal(books, s)
				}
				statuses, err := books.StatementStatuses(s)
				if err != nil {
					return fmt.Errorf("%s: %w", path, err)
				}
				recorded := 0
				for _, status := range statuses {
					if status.Recorded {
						recorded++
					}
				}
				if statements {
					fmt.Fprintln(cmd.OutOrStdout(), "Statement file:", path)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Statement: %d transactions; %d recorded, %d pending. Amounts match statement balances; this is not proof of reconciliation.\n", len(statuses), recorded, len(statuses)-recorded)
				for _, warning := range s.Warnings {
					fmt.Fprintln(cmd.ErrOrStderr(), "Statement notice:", warning)
				}
			}
			return nil
		},
	}
	root.PersistentFlags().StringVar(&config, "config", "wat.yaml", "workspace YAML configuration")
	root.PersistentFlags().StringVar(&statementInbox, "statement-inbox", "", "statement PDF directory under receipts/ (or input directory for quickbooks)")
	root.Flags().StringVar(&statement, "statement", "", "extract or resume a bank statement PDF under receipts/")
	root.Flags().BoolVar(&statements, "statements", false, "review PDF file arguments in supplied order, one at a time")
	root.Flags().StringVar(&extraction, "statement-extraction", "", "seed a new statement cache from reviewed bankstatementparser JSON")
	root.Flags().BoolVar(&statementCheck, "statement-check", false, "extract/validate a statement and print progress without opening the terminal")
	root.Flags().StringVar(&quickBooksRegister, "quickbooks-register", "", "use a QuickBooks bank register for statement defaults")
	root.AddCommand(&cobra.Command{
		Use:   "config-path chart-defs",
		Short: "Print validated workspace-relative configuration paths",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] != "chart-defs" {
				return fmt.Errorf("unknown configuration path %q", args[0])
			}
			for _, path := range cfg.ChartDefPaths {
				if _, err := fmt.Fprintln(cmd.OutOrStdout(), path); err != nil {
					return err
				}
			}
			return nil
		},
	}, &cobra.Command{
		Use:   "reopen-reconciliation SELECTOR",
		Short: "Undo Finish for a statement and later dependent reconciliations",
		Long: "Reopen a finished reconciliation selected by transaction ID, statement hash prefix, " +
			"period start/end date, or START..END. Recorded journal entries remain unchanged.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reopened, err := wat.ReopenReconciliationBySelector(cfg, args[0])
			if err != nil {
				return err
			}
			for _, checkpoint := range reopened {
				fmt.Fprintf(
					cmd.OutOrStdout(),
					"Reopened reconciliation %s to %s for %s; recorded entries remain unchanged.\n",
					checkpoint.Period.Start,
					checkpoint.Period.End,
					checkpoint.BankAccount,
				)
			}
			return nil
		},
	})
	var checkDetails bool
	check := &cobra.Command{
		Use:   "check",
		Short: "Validate books, payees, posting accounts, accruals and linked receipts",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := books.CheckReport(cmd.OutOrStdout(), checkDetails); err != nil {
				return err
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), "Books pass hledger strict/payee, CPUC account, accrual and receipt checks.")
			return err
		},
	}
	check.Flags().BoolVar(&checkDetails, "details", false, "show every undeclared payee location and the original hledger diagnostic")
	root.AddCommand(check, &cobra.Command{
		Use:   "accounts",
		Short: "List local posting accounts and CPUC titles",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			accounts, err := books.PostingAccounts()
			if err != nil {
				return err
			}
			output := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(output, "LOCAL ACCOUNT\tCPUC TITLE")
			for _, account := range accounts {
				fmt.Fprintf(
					output,
					"%s\t%s\n",
					account.Name,
					strings.ReplaceAll(account.FormalName, "-", " "),
				)
				if account.FormalComment != "" {
					fmt.Fprintf(output, "\t%s\n", account.FormalComment)
				}
			}
			return output.Flush()
		},
	}, &cobra.Command{
		Use:   "report NAME",
		Short: "Show an hledger report",
		Long:  "Reports: " + wat.ReportNames(),
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			text, err := books.Report(args[0])
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), text)
			return err
		},
	})
	var historySearch string
	history := &cobra.Command{
		Use: "history", Short: "Show canonical transaction names; search names, aliases, dates and memos",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			entries, err := books.JournalEntries()
			if err != nil {
				return err
			}
			output := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			for _, entry := range wat.FilterJournalEntries(entries, historySearch) {
				if _, err := fmt.Fprintf(output, "%s\t%s\t%s\n", entry.Date, entry.ID, entry.Description); err != nil {
					return err
				}
			}
			return output.Flush()
		},
	}
	history.Flags().StringVar(&historySearch, "search", "", "match canonical names, aliases or transaction text")
	root.AddCommand(history)
	quickBooks := &cobra.Command{
		Use:   "quickbooks [FILE...]",
		Short: "Generate an editable journal from QuickBooks reports",
		Long: "Generate a balanced candidate journal without changing the books. " +
			"With no FILE arguments, scan the configured read-only inbox for .xls, .xlsx, and .csv files.",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if quickBooksInspect && quickBooksReview {
				return fmt.Errorf("use either --inspect or --review, not both")
			}
			paths, err := quickBooksFiles(args, statementInbox)
			if err != nil {
				return err
			}
			if quickBooksInspect {
				return books.InspectQuickBooks(
					cmd.Context(),
					paths,
					quickBooksYear,
					cmd.OutOrStdout(),
					cmd.ErrOrStderr(),
				)
			}
			if quickBooksReview {
				return wat.RunQuickBooksMappingTerminal(
					cmd.Context(),
					books,
					paths,
					quickBooksYear,
					cmd.ErrOrStderr(),
				)
			}
			journal, err := books.GenerateQuickBooksJournal(
				cmd.Context(), paths, quickBooksYear, cmd.ErrOrStderr(),
			)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimRight(journal, "\n"))
			return err
		},
	}
	quickBooks.Flags().IntVar(&quickBooksYear, "year", 0, "four-digit reconstruction year")
	quickBooks.Flags().BoolVar(
		&quickBooksInspect,
		"inspect",
		false,
		"report deterministic extraction diagnostics without calling a model",
	)
	quickBooks.Flags().BoolVar(
		&quickBooksReview,
		"review",
		false,
		"review and save deterministic account mappings without calling a model",
	)
	if err := quickBooks.MarkFlagRequired("year"); err != nil {
		panic(err)
	}
	root.AddCommand(quickBooks)
	var prepaidAccount, coverage, method string
	var apply, acknowledge bool
	spread := &cobra.Command{
		Use: "spread TRANSACTION-ID", Args: cobra.ExactArgs(1),
		Short: "Preview monthly recognition for one saved plant-tax or prepaid insurance posting",
		RunE: func(cmd *cobra.Command, args []string) error {
			text, err := books.SpreadPosting(args[0], prepaidAccount, coverage, method, apply, acknowledge)
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), text)
			return err
		},
	}
	spread.Flags().StringVar(&prepaidAccount, "account", "", "exact full account name of the prepaid debit in this transaction")
	spread.Flags().StringVar(&coverage, "coverage", "", "tax YYYY-H1/H2 or insurance policy's first month YYYY-MM")
	spread.Flags().StringVar(&method, "method", "", "recognition method (accrual for bank-paid plant tax and insurance months ending before funding)")
	spread.Flags().BoolVar(&apply, "apply", false, "save the schedule using the current books instead of previewing it")
	spread.Flags().BoolVar(&acknowledge, "acknowledge", false, "confirm reviewed warnings when applying")
	mustRequireFlags(spread, "account")
	root.AddCommand(spread)
	root.AddCommand(&cobra.Command{
		Use:   "recognition-markers",
		Short: "Show where to add prepaid posting locks or replace numbered locks without writing files",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			text, err := wat.RecognitionMarkers(cfg)
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), text)
			return err
		},
	})
	root.AddCommand(billingCommand(func() *wat.Books { return books }))
	root.AddCommand(registryCommands(func() *wat.Books { return books }, func() wat.Config { return cfg })...)
	return root
}

func checkStatementFiles(paths []string) error {
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("statement file %q: %w", path, err)
		}
		if !info.Mode().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".pdf") {
			return fmt.Errorf("statement is not a regular PDF file: %s", path)
		}
	}
	return nil
}

func quickBooksFiles(arguments []string, inbox string) ([]string, error) {
	paths := append([]string(nil), arguments...)
	if len(paths) == 0 {
		if strings.TrimSpace(inbox) == "" {
			return nil, fmt.Errorf("provide QuickBooks files or configure --statement-inbox")
		}
		entries, err := os.ReadDir(inbox)
		if err != nil {
			return nil, fmt.Errorf("read QuickBooks inbox: %w", err)
		}
		for _, entry := range entries {
			if entry.Type().IsRegular() && quickBooksExtension(entry.Name()) {
				paths = append(paths, filepath.Join(inbox, entry.Name()))
			}
		}
		if len(paths) == 0 {
			return nil, fmt.Errorf("QuickBooks inbox contains no .xls, .xlsx, or .csv files")
		}
	} else if strings.TrimSpace(inbox) != "" {
		for index, path := range paths {
			if !filepath.IsAbs(path) {
				paths[index] = filepath.Join(inbox, path)
			}
		}
	}
	for _, path := range paths {
		if !quickBooksExtension(path) {
			return nil, fmt.Errorf("QuickBooks input must be .xls, .xlsx, or .csv: %s", path)
		}
	}
	slices.Sort(paths)
	return paths, nil
}

func quickBooksExtension(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".xls", ".xlsx", ".csv":
		return true
	default:
		return false
	}
}

func main() {
	if err := command().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "wat:", err)
		os.Exit(1)
	}
}
