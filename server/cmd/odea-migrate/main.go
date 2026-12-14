// Command odea-migrate performs an offline migration from a legacy Odea
// SQLite database to PostgreSQL 17, recalibrates identity sequences, optionally
// uploads attachment files to S3/MinIO, and verifies table-by-table integrity.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"

	"agora/server/internal/adapters/s3"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "odea-migrate: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("odea-migrate", flag.ContinueOnError)
	fs.SetOutput(stderr)

	sqlitePath := fs.String("sqlite", "", "Path to source SQLite database (opened strictly read-only)")
	postgresDSN := fs.String("postgres", getenv("ODEA_DATABASE_URL"), "Target PostgreSQL connection URL (defaults to ODEA_DATABASE_URL)")
	autoMigrate := fs.Bool("auto-migrate", true, "Apply embedded PostgreSQL schema migrations before copying data")
	truncate := fs.Bool("truncate", false, "Truncate target PostgreSQL tables before migrating (default: refuse if non-empty)")
	verifyOnly := fs.Bool("verify-only", false, "Run table-by-table integrity verification without writing to PostgreSQL")
	format := fs.String("format", "text", "Output report format: text or json")
	attachmentsDir := fs.String("attachments-dir", "", "Optional directory containing legacy attachment files to upload to S3/MinIO")

	if err := fs.Parse(args); err != nil {
		return err
	}

	outFormat := strings.ToLower(strings.TrimSpace(*format))
	if outFormat != "text" && outFormat != "json" {
		return fmt.Errorf("invalid --format %q (expected text or json)", *format)
	}

	secretKeys, err := loadSecretKeyRing(getenv)
	if err != nil {
		return err
	}

	var objStore ports.ObjectStore
	if strings.TrimSpace(*attachmentsDir) != "" && strings.TrimSpace(getenv("ODEA_S3_ENDPOINT")) != "" {
		bucket := getenv("ODEA_S3_BUCKET")
		if bucket == "" {
			bucket = "agora-attachments"
		}
		s3Store, err := s3.NewObjectStore(s3.Config{
			Endpoint:  getenv("ODEA_S3_ENDPOINT"),
			AccessKey: getenv("ODEA_S3_ACCESS_KEY"),
			SecretKey: getenv("ODEA_S3_SECRET_KEY"),
			Bucket:    bucket,
			Region:    getenv("ODEA_S3_REGION"),
			UseSSL:    parseBoolEnv(getenv("ODEA_S3_USE_SSL")),
		})
		if err != nil {
			return fmt.Errorf("init s3 object store: %w", err)
		}
		defer s3Store.CloseIdleConnections()
		objStore = s3Store
	}

	migrator, err := NewMigrator(ctx, Config{
		SQLitePath:     *sqlitePath,
		PostgresDSN:    *postgresDSN,
		AutoMigrate:    *autoMigrate,
		Truncate:       *truncate,
		VerifyOnly:     *verifyOnly,
		AttachmentsDir: *attachmentsDir,
		SecretKeys:     secretKeys,
		ObjectStore:    objStore,
	})
	if err != nil {
		return err
	}
	defer migrator.Close()

	report, runErr := migrator.Run(ctx)

	if len(report.Tables) > 0 || runErr == nil {
		if err := writeReport(stdout, outFormat, report); err != nil {
			return err
		}
	}
	return runErr
}

func loadSecretKeyRing(getenv func(string) string) (domain.SecretKeyRing, error) {
	keyID := getenv("ODEA_SECRET_KEY_ID")
	if keyID == "" {
		keyID = "v1"
	}
	if hexKey := strings.TrimSpace(getenv("ODEA_SECRET_KEY")); hexKey != "" {
		ring, err := domain.NewSecretKeyRingFromHex(keyID, hexKey)
		if err != nil {
			return domain.SecretKeyRing{}, fmt.Errorf("parse ODEA_SECRET_KEY: %w", err)
		}
		return ring, nil
	}
	ring, err := domain.NewEphemeralSecretKeyRing(keyID)
	if err != nil {
		return domain.SecretKeyRing{}, fmt.Errorf("generate ephemeral secret key: %w", err)
	}
	return ring, nil
}

func parseBoolEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func writeReport(w io.Writer, format string, rep Report) error {
	if format == "json" {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}

	_, _ = fmt.Fprintf(w, "Odea SQLite -> PostgreSQL Migration Report (%s)\n", rep.Mode)
	_, _ = fmt.Fprintf(w, "SQLite user_version : %d\n", rep.SQLiteSchemaVersion)
	_, _ = fmt.Fprintf(w, "Tables total        : %d (%d non-empty)\n", rep.TablesTotal, rep.TablesMigrated)
	_, _ = fmt.Fprintf(w, "Total rows          : sqlite=%d pg=%d\n", rep.TotalSQLiteRows, rep.TotalPGRows)
	if rep.Mode == "migrate" {
		_, _ = fmt.Fprintf(w, "Sequences reset     : %d\n", rep.SequencesReset)
	}
	if rep.AttachmentsUploaded > 0 || rep.AttachmentsMissing > 0 {
		_, _ = fmt.Fprintf(w, "Attachments         : uploaded=%d missing=%d\n", rep.AttachmentsUploaded, rep.AttachmentsMissing)
	}
	_, _ = fmt.Fprintf(w, "Mismatches          : %d\n", rep.Mismatches)
	_, _ = fmt.Fprintf(w, "Duration            : %d ms\n", rep.DurationMS)
	_, _ = fmt.Fprintln(w)

	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "TABLE\tSQLITE_ROWS\tPG_ROWS\tSQLITE_MAX_ID\tPG_MAX_ID\tSTATUS")
	for _, t := range rep.Tables {
		if t.SQLiteRows == 0 && t.PGRows == 0 && t.OK {
			continue
		}
		status := "OK"
		if !t.OK {
			status = "MISMATCH: " + t.Error
		}
		_, _ = fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\n",
			t.Table, t.SQLiteRows, t.PGRows, t.SQLiteMaxID, t.PGMaxID, status)
	}
	return tw.Flush()
}
