package main

import (
	"encoding/json"
	"fmt"
	"os"

	"context"
	"github.com/jmacd/caspar.water/cmd/internal/wat"
	"github.com/spf13/cobra"
	"golang.org/x/term"
	"time"
)

func reviewTTY(cmd *cobra.Command) bool {
	in, inOK := cmd.InOrStdin().(*os.File)
	out, outOK := cmd.OutOrStdout().(*os.File)
	return inOK && outOK && os.Getenv("TERM") != "dumb" && os.Getenv("TERM") != "" &&
		term.IsTerminal(int(in.Fd())) && term.IsTerminal(int(out.Fd()))
}

func billingCommand(getBooks func() *wat.Books) *cobra.Command {
	root := &cobra.Command{
		Use: "billing", Short: "Review pending costs and assess service through a chosen cutoff",
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.NoArgs(cmd, args); err != nil {
				return err
			}
			if !reviewTTY(cmd) {
				return fmt.Errorf("interactive billing needs a terminal; use billing review or billing close for plain output")
			}
			return nil
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			return wat.RunBillingCloseTerminal(getBooks())
		},
	}
	var rd, cd wat.BillingDates
	var reviewPolicy string
	var plain, allExpenses bool
	review := &cobra.Command{
		Use: "review [YYYY-MM]", Short: "Inspect expenses by month and billing-related balances over an inclusive period", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("policy") && reviewPolicy == "" {
				return fmt.Errorf("--policy requires a billing-policy YAML file")
			}
			if len(args) != 0 {
				rd.Month = args[0]
			}
			if !plain && reviewTTY(cmd) {
				return getBooks().BrowseBillingReview(rd, reviewPolicy, allExpenses)
			}
			text, err := getBooks().BillingReview(rd, reviewPolicy, allExpenses)
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), text)
			return err
		},
	}
	const policyHelp = "use a standalone billing-policy YAML instead of the workspace billing settings"
	review.Flags().StringVar(&reviewPolicy, "policy", "", policyHelp)
	review.Flags().BoolVar(&allExpenses, "all-expenses", false, "show the all-posted subtotal and nonbillable expense rows for comparison (policy exclusions still apply)")
	review.Flags().BoolVar(&plain, "plain", false, "print the worksheet instead of browsing it (automatic when piped)")
	var opt wat.BillingOptions
	closeMonth := &cobra.Command{
		Use: "close [YYYY-MM]", Short: "Preview assessments; --apply TOKEN records the reviewed batch and cutoff", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("policy") && opt.Policy == "" {
				return fmt.Errorf("--policy requires a billing-policy YAML file")
			}
			if len(args) != 0 {
				cd.Month = args[0]
			}
			text, err := getBooks().BillingClosePeriod(cd, opt)
			if err != nil {
				return err
			}
			if opt.Output != "" {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), "Created separate assessment journal:", opt.Output)
			} else {
				_, err = fmt.Fprint(cmd.OutOrStdout(), text)
			}
			return err
		},
	}
	f := closeMonth.Flags()
	f.StringVar(&opt.Policy, "policy", "", policyHelp)
	f.StringVar(&opt.MarginPercent, "margin-percent", "", "markup on billable costs, e.g. 5.25 for 5.25%")
	f.StringVarP(&opt.Output, "output", "o", "", "new .journal outside the workspace (default: preview on stdout)")
	f.StringVar(&opt.Apply, "apply", "", "apply the exact preview by its review token (writes the assessment journal)")
	var kd wat.BillingDates
	var ai, details bool
	checks := &cobra.Command{Use: "checks [YYYY-MM]", Short: "Inspect readiness for any period, including an already posted bill", Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				kd.Month = args[0]
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 3*time.Minute)
			defer cancel()
			var text string
			var err error
			if details || ai {
				text, err = getBooks().BillingReadiness(ctx, kd, ai)
			} else {
				text, err = getBooks().BillingCheckSummary(ctx, kd)
			}
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), text)
			return err
		}}
	checks.Flags().BoolVar(&details, "details", false, "show every check and the full operator evidence")
	checks.Flags().BoolVar(&ai, "ai", false, "include optional operator advice in the detailed report; never changes whether the bill may post")
	for cmd, dates := range map[*cobra.Command]*wat.BillingDates{review: &rd, closeMonth: &cd, checks: &kd} {
		cmd.Flags().StringVar(&dates.From, "from", "", "first included day; defaults to the day after the last applied cutoff")
		cmd.Flags().StringVar(&dates.Through, "through", "", "last included day, YYYY-MM-DD")
	}
	mustRequireFlags(closeMonth, "margin-percent")
	var accounts []string
	var statements bool
	costs := &cobra.Command{
		Use: "costs", Short: "Export monthly billable costs for closed periods as JSON, by formal CPUC account",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			books := getBooks()
			export := books.BillingCosts
			if statements {
				export = books.FinancialReport
			}
			report, err := export(accounts)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(report)
		},
	}
	costs.Flags().StringSliceVar(&accounts, "accounts", nil, "allow only these CPUC expense numbers (comma-separated)")
	costs.Flags().BoolVar(&statements, "statements", false, "also include full aggregate profit and loss and balance sheets for local review")
	mustRequireFlags(costs, "accounts")
	root.AddCommand(review, closeMonth, checks, costs)
	return root
}
