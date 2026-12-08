// Command onemc runs operational tasks.
//
//	onemc migrate up|down|status|version
//	onemc import members [--dry-run] [--intake-year 2026] <sheet.csv>
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"

	"github.com/1-Million-Club/one-million-backend/internal/config"
	"github.com/1-Million-Club/one-million-backend/internal/database"
	"github.com/1-Million-Club/one-million-backend/internal/importer"
)

const usage = `usage:
  onemc migrate up|down|status|version
  onemc import members [--dry-run] [--intake-year 2026] <sheet.csv>`

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		slog.Error("onemc failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) < 2 {
		return errors.New(usage)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	switch args[0] {
	case "migrate":
		if err := database.Migrate(ctx, cfg.DB.DSN(), args[1]); err != nil {
			return err
		}
		slog.Info("migrate finished", "command", args[1])
		return nil
	case "import":
		if args[1] != "members" {
			return errors.New(usage)
		}
		return importMembers(ctx, cfg, args[2:], out)
	default:
		return errors.New(usage)
	}
}

func importMembers(ctx context.Context, cfg *config.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("import members", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "check the file and report problems without changing members")
	intakeYear := fs.Int("intake-year", 2026, "the year these members first joined")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New(usage)
	}

	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return fmt.Errorf("reading sheet: %w", err)
	}
	sum := sha256.Sum256(data)

	sheet, err := importer.ReadSheet(bytes.NewReader(data))
	if err != nil {
		return err
	}

	pool, err := database.Connect(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer pool.Close()

	res, err := importer.ImportMembers(ctx, pool, sheet, importer.MemberOptions{
		DryRun: *dryRun, FileSHA256: sum[:], IntakeYear: *intakeYear,
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "\nColumn 3 of this sheet: %s\n", sheet.ColumnC)
	printMemberResult(out, res)
	return nil
}

// printMemberResult shows counts and problems by line number. It never prints
// a name, email or amount; phones appear only masked.
func printMemberResult(out io.Writer, res *importer.MemberResult) {
	mode := "REAL RUN"
	if res.DryRun {
		mode = "DRY RUN (nothing was changed)"
	}
	fmt.Fprintf(out, "\n%s, import run %d\n\n", mode, res.RunID)
	created, updated := "created", "updated"
	if res.DryRun {
		created, updated = "would be created", "would be updated"
	}
	for _, line := range []struct {
		label string
		n     int
	}{
		{"rows read", res.Read}, {created, res.Created}, {updated, res.Updated},
		{"unchanged", res.Unchanged}, {"refused", len(res.Refused)}, {"warnings", len(res.Warnings)},
	} {
		fmt.Fprintf(out, "  %-18s %d\n", line.label, line.n)
	}

	printProblems(out, "Refused rows (not imported)", res.Refused)
	printProblems(out, "Warnings (imported, worth a look)", res.Warnings)
	fmt.Fprintln(out)
}

func printProblems(out io.Writer, title string, problems []importer.Problem) {
	if len(problems) == 0 {
		return
	}
	fmt.Fprintf(out, "\n%s\n", title)
	tw := tabwriter.NewWriter(out, 2, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "  LINE\tCOLUMN\tREASON\tDETAIL")
	for _, p := range problems {
		fmt.Fprintf(tw, "  %d\t%s\t%s\t%s\n", p.Line, p.Column, p.Code, p.Hint)
	}
	_ = tw.Flush()
}
