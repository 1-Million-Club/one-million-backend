// Command onemc runs the API and operational tasks.
//
//	onemc serve
//	onemc migrate up|down|status|version
//	onemc import members [--dry-run] [--intake-year 2026] [--intake-label "Cohort 1"] <sheet.csv>
//	onemc import memberships [--dry-run] --year 2027 <list.csv>
//	onemc learn list|add|edit|publish|hide|attach|detach
//	onemc import backfill [--dry-run] [--year 2026] <sheet.csv>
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
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/adminauth"
	"github.com/1-Million-Club/one-million-backend/internal/config"
	"github.com/1-Million-Club/one-million-backend/internal/contributions"
	"github.com/1-Million-Club/one-million-backend/internal/database"
	"github.com/1-Million-Club/one-million-backend/internal/identity"
	"github.com/1-Million-Club/one-million-backend/internal/importer"
	"github.com/1-Million-Club/one-million-backend/internal/jobs"
	"github.com/1-Million-Club/one-million-backend/internal/leaderboard"
	"github.com/1-Million-Club/one-million-backend/internal/learn"
	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/notify"
	"github.com/1-Million-Club/one-million-backend/internal/server"
	"github.com/1-Million-Club/one-million-backend/internal/storage"
)

const usage = `usage:
  onemc serve
  onemc migrate up|down|status|version
  onemc import members [--dry-run] [--intake-year 2026] [--intake-label "Cohort 1"] <sheet.csv>
  onemc import memberships [--dry-run] --year 2027 <list.csv>
  onemc import backfill [--dry-run] [--year 2026] <sheet.csv>
  onemc admin add <email> <name>
  onemc admin remove <email>
  onemc admin list
  onemc learn list|add|edit|publish|hide|attach|detach`

func main() { os.Exit(realMain()) }

// realMain returns the exit code, so deferred cleanup runs before os.Exit.
func realMain() int {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		slog.Error("onemc failed", "error", err)
		return 1
	}
	return 0
}

func run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 || (args[0] != "serve" && len(args) < 2) {
		return errors.New(usage)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel})))

	switch args[0] {
	case "serve":
		return serve(ctx, cfg)
	case "migrate":
		if err := database.Migrate(ctx, cfg.DB.DSN(), args[1]); err != nil {
			return err
		}
		slog.Info("migrate finished", "command", args[1])
		return nil
	case "admin":
		return adminCommand(ctx, cfg, args[1:], out)
	case "learn":
		return learnCommand(ctx, cfg, args[1:], out)
	case "import":
		switch args[1] {
		case "members":
			return importMembers(ctx, cfg, args[2:], out)
		case "memberships":
			return importMemberships(ctx, cfg, args[2:], out)
		case "backfill":
			return importBackfill(ctx, cfg, args[2:], out)
		}
		return errors.New(usage)
	default:
		return errors.New(usage)
	}
}

func importMembers(ctx context.Context, cfg *config.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("import members", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "check the file and report problems without changing members")
	intakeYear := fs.Int("intake-year", 2026, "the year these members first joined")
	intakeLabel := fs.String("intake-label", "", `the group within the year, for example "Cohort 2"`)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New(usage)
	}

	sheet, sum, err := loadSheet(fs.Arg(0))
	if err != nil {
		return err
	}
	pool, err := database.Connect(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer pool.Close()

	res, err := importer.ImportMembers(ctx, pool, sheet, importer.MemberOptions{
		DryRun: *dryRun, FileSHA256: sum[:], IntakeYear: *intakeYear, IntakeLabel: *intakeLabel,
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "\nColumn 3 of this sheet: %s\n", sheet.ColumnC)
	printMemberResult(out, res)
	return nil
}

func importMemberships(ctx context.Context, cfg *config.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("import memberships", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "check the list and report problems without changing memberships")
	year := fs.Int("year", 0, "the year these members are active for")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 || *year == 0 {
		return errors.New(usage)
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		return fmt.Errorf("reading list: %w", err)
	}
	list, err := importer.ReadList(bytes.NewReader(data))
	if err != nil {
		return err
	}
	pool, err := database.Connect(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer pool.Close()

	sum := sha256.Sum256(data)
	res, err := importer.ImportMemberships(ctx, pool, list, importer.MembershipOptions{DryRun: *dryRun, FileSHA256: sum[:], Year: *year})
	if err != nil {
		return err
	}
	mode, created := modeReal, "switched on"
	if res.DryRun {
		mode, created = modeDry, "would be switched on"
	}
	fmt.Fprintf(out, "\nMemberships for %d, %s, import run %d\n\n", *year, mode, res.RunID)
	printCounts(out, []countLine{
		{labelRead, res.Read}, {created, res.Created}, {"already active", res.Unchanged}, {"refused rows", len(res.Refused)},
	})
	printProblems(out, "Refused rows (not switched on)", res.Refused)
	printProblems(out, "Warnings (worth a look)", res.Warnings)
	fmt.Fprintln(out)
	return nil
}

func importBackfill(ctx context.Context, cfg *config.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("import backfill", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "check the file and report problems without changing contributions")
	year := fs.Int("year", 2026, "the year the sheet's January to December columns belong to")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New(usage)
	}
	sheet, sum, err := loadSheet(fs.Arg(0))
	if err != nil {
		return err
	}
	pool, err := database.Connect(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer pool.Close()

	res, err := importer.ImportBackfill(ctx, pool, sheet, importer.BackfillOptions{
		DryRun: *dryRun, FileSHA256: sum[:], Year: *year,
	})
	if err != nil {
		return err
	}

	mode := modeReal
	created, updated, voided := "contributions created", "amounts updated", "months voided"
	if res.DryRun {
		mode = modeDry
		created, updated, voided = "would be created", "would be updated", "would be voided"
	}
	fmt.Fprintf(out, "\nBackfill for %d, %s, import run %d\n\n", *year, mode, res.RunID)
	printCounts(out, []countLine{
		{labelRead, res.Read}, {"members matched", res.Members}, {created, res.Created},
		{updated, res.Updated}, {voided, res.Voided}, {"months unchanged", res.Unchanged},
		{"refused rows", len(res.Refused)}, {"warnings", len(res.Warnings)},
	})
	printProblems(out, "Refused rows (not imported)", res.Refused)
	printProblems(out, "Warnings (worth a look)", res.Warnings)
	fmt.Fprintln(out)
	return nil
}

func loadSheet(path string) (*importer.Sheet, [32]byte, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the operator names the file on the command line
	if err != nil {
		return nil, [32]byte{}, fmt.Errorf("reading sheet: %w", err)
	}
	sheet, err := importer.ReadSheet(bytes.NewReader(data))
	if err != nil {
		return nil, [32]byte{}, err
	}
	return sheet, sha256.Sum256(data), nil
}

// Shared by the import reports.
const (
	modeReal  = "REAL RUN"
	modeDry   = "DRY RUN (nothing was changed)"
	labelRead = "rows read"
)

type countLine struct {
	label string
	n     int
}

func printCounts(out io.Writer, lines []countLine) {
	for _, l := range lines {
		fmt.Fprintf(out, "  %-20s %d\n", l.label, l.n)
	}
}

// printMemberResult shows counts and problems by line number. It never prints
// a name, email or amount; phones appear only masked.
func printMemberResult(out io.Writer, res *importer.MemberResult) {
	mode := modeReal
	if res.DryRun {
		mode = modeDry
	}
	fmt.Fprintf(out, "\n%s, import run %d\n\n", mode, res.RunID)
	created, updated := "created", "updated"
	if res.DryRun {
		created, updated = "would be created", "would be updated"
	}
	printCounts(out, []countLine{
		{labelRead, res.Read}, {created, res.Created}, {updated, res.Updated},
		{"unchanged", res.Unchanged}, {"refused", len(res.Refused)}, {"warnings", len(res.Warnings)},
	})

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

// serve runs the API until SIGINT or SIGTERM, then drains in-flight requests.
// adminCommand manages the reviewer list.
func adminCommand(ctx context.Context, cfg *config.Config, args []string, out io.Writer) error {
	pool, err := database.Connect(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer pool.Close()

	switch {
	case args[0] == "add" && len(args) == 3:
		if err := adminauth.AddReviewer(ctx, pool, args[1], args[2]); err != nil {
			return err
		}
		fmt.Fprintf(out, "Added %s. They can sign in with the Google account for that email.\n", args[1])
	case args[0] == "remove" && len(args) == 2:
		if err := adminauth.RemoveReviewer(ctx, pool, args[1]); err != nil {
			return err
		}
		fmt.Fprintf(out, "Removed %s. Their sessions have ended.\n", args[1])
	case args[0] == "list" && len(args) == 1:
		list, err := adminauth.ListReviewers(ctx, pool)
		if err != nil {
			return err
		}
		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "EMAIL\tNAME\tACTIVE\tSIGNED IN BEFORE\tADDED")
		for _, r := range list {
			fmt.Fprintf(tw, "%s\t%s\t%t\t%t\t%s\n", r.Email, r.Name, r.Active, r.SignedInAt, r.AddedAt.Format("2006-01-02"))
		}
		_ = tw.Flush()
	default:
		return errors.New(usage)
	}
	return nil
}

func otpSender(cfg *config.Config) (identity.Sender, error) {
	switch cfg.Auth.OTPSender {
	case "log":
		slog.Warn("OTP_SENDER=log: codes are written to the log, not sent")
		return identity.LogSender{Logger: slog.Default()}, nil
	case "zend":
		z := cfg.Auth.Zend
		if z.WhatsAppTemplateID == "" {
			slog.Warn("ZEND_WHATSAPP_TEMPLATE_ID is empty: numbers outside Ghana can't get codes")
		}
		return identity.ZendSender{
			APIKey: z.APIKey, BaseURL: z.BaseURL, SenderID: z.SenderID,
			WhatsAppTemplateID: z.WhatsAppTemplateID, WhatsAppCodeParam: z.WhatsAppCodeParam,
		}, nil
	default:
		return nil, fmt.Errorf("unknown OTP_SENDER %q", cfg.Auth.OTPSender)
	}
}

// openStore returns nil when no bucket is configured.
func openStore(cfg *config.Config) (storage.Store, error) {
	if !cfg.Storage.Enabled() {
		return nil, nil
	}
	return storage.NewR2(storage.R2Config{
		AccountID:       cfg.Storage.AccountID,
		AccessKeyID:     cfg.Storage.AccessKeyID,
		SecretAccessKey: cfg.Storage.SecretAccessKey,
		Bucket:          cfg.Storage.Bucket,
		Endpoint:        cfg.Storage.Endpoint,
	})
}

func serve(ctx context.Context, cfg *config.Config) error {
	if err := cfg.ValidateForServe(); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	sender, err := otpSender(cfg)
	if err != nil {
		return err
	}

	pool, err := database.Connect(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer pool.Close()

	ids := identity.NewService(identity.Options{
		DB:          pool,
		Sender:      sender,
		TokenSecret: cfg.Auth.TokenSecret,
		HashSecret:  cfg.Auth.HashSecret,
		Logger:      slog.Default(),
	})
	if cfg.Auth.GoogleClientID == "" {
		slog.Warn("GOOGLE_CLIENT_ID is empty: reviewers can't sign in")
	}
	admins := adminauth.NewService(adminauth.Options{
		DB:         pool,
		Google:     adminauth.GoogleVerifier{ClientID: cfg.Auth.GoogleClientID},
		HashSecret: cfg.Auth.HashSecret,
		Logger:     slog.Default(),
	})
	store, err := openStore(cfg)
	if err != nil {
		return err
	}
	if store == nil {
		slog.Warn("R2_ACCOUNT_ID is empty: proof uploads are off")
	}
	var push notify.Sender
	if cfg.FCMCredentials != "" {
		fcm, err := notify.NewFCM(cfg.FCMCredentials)
		if err != nil {
			return err
		}
		push = fcm
	} else {
		slog.Warn("FCM_CREDENTIALS_BASE64 is empty: messages reach the inbox but aren't pushed")
	}
	inbox, err := notify.NewService(notify.Options{DB: pool, Push: push, Logger: slog.Default()})
	if err != nil {
		return err
	}
	contribs := contributions.NewService(contributions.Options{DB: pool, Store: store, Notify: inbox, Logger: slog.Default()})
	boards := leaderboard.NewService(pool, nil)
	secureCookies := cfg.Env != config.EnvDevelopment
	handler, err := server.New(server.Deps{
		Logger: slog.Default(),
		DB:     pool,
		App: server.AppHandlers{
			IdentityHandlers:      identity.NewHandlers(ids, secureCookies),
			MembersHandlers:       members.NewHandlers(members.NewService(members.Options{DB: pool, Logger: slog.Default()})),
			ContributionsHandlers: contributions.NewHandlers(contribs),
			LeaderboardHandlers:   leaderboard.NewHandlers(boards),
			NotifyHandlers:        notify.NewHandlers(inbox),
			LearnHandlers:         learn.NewHandlers(learn.NewService(pool, store, nil)),
		},
		Auth: ids,
		Admin: server.AdminHandlers{
			Handlers:       adminauth.NewHandlers(admins, secureCookies),
			ReviewHandlers: contributions.NewReviewHandlers(contribs),
		},
		AdminAuth:     admins,
		SecureCookies: secureCookies,
		TrustProxy:    cfg.Auth.TrustProxy,
	})
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}

	// Not tied to ctx: a running job gets to finish during shutdown.
	worker, err := jobs.New(jobs.Options{
		DB: pool, Contributions: contribs, Leaderboard: boards, Notify: inbox, Logger: slog.Default(),
	})
	if err != nil {
		return err
	}
	if err := worker.Start(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("starting jobs (has `migrate up` run?): %w", err)
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("api listening", "addr", cfg.HTTP.Addr, "env", cfg.Env)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("api server: %w", err)
	case <-ctx.Done():
	}

	slog.Info("shutting down", "timeout", cfg.HTTP.ShutdownTimeout.String())
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
	defer cancel()
	if err := errors.Join(srv.Shutdown(shutdownCtx), worker.Stop(shutdownCtx)); err != nil {
		return fmt.Errorf("shutting down: %w", err)
	}
	slog.Info("stopped")
	return nil
}
