// cmd/promote is a CLI tool for promoting device roles.
//
// Usage:
//
//	promote list                         — list all identified devices
//	promote link [--apply] <prefix>...    — preview or apply owner linking and run renumbering
//	promote <prefix> <role>              — set role for device matching fingerprint prefix
//	promote <prefix> <role> "New Alias"  — set role + alias
//
// Valid roles: user, beta, editor, admin.
// The tool connects directly to the database via DATABASE_URL.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"profitofexile/internal/bossloot"
	"profitofexile/internal/db"
	"profitofexile/internal/device"
)

// validRoles is the role vocabulary this CLI accepts. The values come from
// internal/device so the roles the CLI can assign and the roles Entitlements
// recognises cannot drift apart.
var validRoles = []string{device.RoleUser, device.RoleBeta, device.RoleEditor, device.RoleAdmin}

func main() {
	if err := runCLI(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func runCLI(args []string, out io.Writer) error {
	if len(args) == 0 {
		printUsage()
		return errors.New("command required")
	}
	switch args[0] {
	case "help", "--help", "-h":
		printUsage()
		return nil
	}

	ctx := context.Background()
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgresql://profitofexile:profitofexile@postgres:5432/profitofexile"
	}

	pool, err := db.NewPool(ctx, dbURL)
	if err != nil {
		return fmt.Errorf("database connection failed: %w", err)
	}
	defer pool.Close()

	repo := device.NewRepository(pool)

	switch args[0] {
	case "list":
		return runList(ctx, repo)
	case "stats":
		return runStats(ctx, repo)
	case "link":
		return runLink(ctx, pool, args[1:], out)
	default:
		return runPromote(ctx, repo, args)
	}
}

func runLink(ctx context.Context, pool *pgxpool.Pool, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("promote link", flag.ContinueOnError)
	flags.SetOutput(out)
	apply := flags.Bool("apply", false, "link devices and renumber boss loot runs")
	if err := flags.Parse(args); err != nil {
		return err
	}
	prefixes := flags.Args()
	if len(prefixes) == 0 {
		return errors.New("usage: promote link [--apply] <prefix>...")
	}
	if slices.Contains(prefixes, "") {
		return errors.New("device prefix cannot be empty")
	}
	var err error
	for range 2 {
		err = linkDevices(ctx, pool, prefixes, *apply, out)
		if !errors.Is(err, device.ErrOwnerChanged) {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("link devices: %w. Re-run the command", err)
	}
	return nil
}

func linkDevices(ctx context.Context, pool *pgxpool.Pool, prefixes []string, apply bool, out io.Writer) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	repo := device.NewRepository(tx)
	fingerprints := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		d, err := repo.GetByPrefix(ctx, prefix)
		if err != nil {
			short := shortFingerprint(prefix)
			switch {
			case errors.Is(err, device.ErrNotFound):
				return fmt.Errorf("look up device %q: %w", short, device.ErrNotFound)
			case errors.Is(err, device.ErrAmbiguousPrefix):
				return fmt.Errorf("look up device %q: %w", short, device.ErrAmbiguousPrefix)
			default:
				return fmt.Errorf("database lookup failed for device %q", short)
			}
		}
		fingerprints = append(fingerprints, d.Fingerprint)
	}

	var mapping []bossloot.Renumbering
	if apply {
		ownerID, err := device.LinkOwner(ctx, tx, fingerprints)
		if err != nil {
			return err
		}
		mapping, err = bossloot.RenumberGroup(ctx, tx, ownerID)
		if err != nil {
			return err
		}
	} else {
		plan, err := device.ResolveOwner(ctx, tx, fingerprints)
		if err != nil {
			return err
		}
		mapping, err = bossloot.PlanRenumber(ctx, tx, plan.Members)
		if err != nil {
			return err
		}
	}
	for _, run := range mapping {
		reason := ""
		if run.Duplicate != "" {
			reason = " (" + run.Duplicate + ")"
		}
		if _, err := fmt.Fprintf(out, "%s %s %s v%d %d → %d%s\n", shortFingerprint(run.Fingerprint),
			run.Boss, run.ProfileKey, run.ProfileVersion, run.OldNumber, run.NewNumber, reason); err != nil {
			return err
		}
	}
	if apply {
		return tx.Commit(ctx)
	}
	return tx.Rollback(ctx)
}

func shortFingerprint(fingerprint string) string {
	return fingerprint[:min(len(fingerprint), 8)]
}

func runList(ctx context.Context, repo *device.Repository) error {
	devices, err := repo.ListIdentified(ctx)
	if err != nil {
		return fmt.Errorf("list identified devices: %w", err)
	}

	if len(devices) == 0 {
		fmt.Println("No identified devices found.")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "PREFIX\tALIAS\tROLE\tBANNED\tVERSION\tLAST SEEN")
	fmt.Fprintln(w, "------\t-----\t----\t------\t-------\t---------")
	for _, d := range devices {
		prefix := shortFingerprint(d.Fingerprint)

		alias := "-"
		if d.Alias != nil {
			alias = *d.Alias
		}

		banned := "no"
		if d.Banned {
			banned = "YES"
		}

		version := "-"
		if d.AppVersion != nil {
			version = *d.AppVersion
		}

		lastSeen := d.LastSeen.Format(time.RFC3339)

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", prefix, alias, d.Role, banned, version, lastSeen)
	}
	return w.Flush()
}

func runPromote(ctx context.Context, repo *device.Repository, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: promote <prefix> <role> [alias]\n\nRun 'promote help' for details")
	}

	prefix := args[0]
	role := args[1]
	alias := ""
	if len(args) >= 3 {
		alias = args[2]
	}

	if !slices.Contains(validRoles, role) {
		return fmt.Errorf("invalid role %q — must be one of: %s", role, strings.Join(validRoles, ", "))
	}

	d, err := repo.GetByPrefix(ctx, prefix)
	if err != nil {
		if errors.Is(err, device.ErrNotFound) {
			return fmt.Errorf("no device found with fingerprint prefix %q", prefix)
		}
		if errors.Is(err, device.ErrAmbiguousPrefix) {
			return fmt.Errorf("prefix %q matches multiple devices — use a longer prefix", prefix)
		}
		return fmt.Errorf("lookup device: %w", err)
	}

	if err := repo.SetRole(ctx, d.Fingerprint, role, alias); err != nil {
		return fmt.Errorf("set role: %w", err)
	}

	displayAlias := "-"
	if alias != "" {
		displayAlias = alias
	} else if d.Alias != nil {
		displayAlias = *d.Alias
	}

	fmt.Printf("Device %s promoted to %s (alias: %s)\n", shortFingerprint(d.Fingerprint), role, displayAlias)
	return nil
}

func runStats(ctx context.Context, repo *device.Repository) error {
	s, err := repo.Stats(ctx)
	if err != nil {
		return err
	}

	inactive := s.Total - s.Active8h - s.Active24h - s.Active7d
	fmt.Printf("Total devices:  %d\n", s.Total)
	fmt.Printf("Active (8h):    %d\n", s.Active8h)
	fmt.Printf("Active (8h-24h):%d\n", s.Active24h)
	fmt.Printf("Active (24h-7d):%d\n", s.Active7d)
	fmt.Printf("Inactive (>7d): %d\n", inactive)
	fmt.Printf("Identified:     %d\n", s.Identified)
	fmt.Printf("Banned:         %d\n", s.Banned)

	fmt.Print("\nBy role: ")
	first := true
	for role, count := range s.ByRole {
		if !first {
			fmt.Print(", ")
		}
		fmt.Printf("%s=%d", role, count)
		first = false
	}
	fmt.Println()

	fmt.Println("By version:")
	versions := make([]string, 0, len(s.ByVersion))
	for v := range s.ByVersion {
		versions = append(versions, v)
	}
	sort.Slice(versions, func(i, j int) bool {
		return compareSemver(versions[i], versions[j]) < 0
	})
	for _, v := range versions {
		fmt.Printf("  %s = %d\n", v, s.ByVersion[v])
	}

	return nil
}

// compareSemver compares two version strings like "0.4.1" and "0.5.0".
// Returns -1, 0, or 1. Non-numeric parts sort after numeric ones.
func compareSemver(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var na, nb int
		if i < len(pa) {
			na, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			nb, _ = strconv.Atoi(pb[i])
		}
		if na < nb {
			return -1
		}
		if na > nb {
			return 1
		}
	}
	return 0
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `Usage: promote <command>

Commands:
  list                         List all identified devices
  stats                        Show device statistics (total, active, by role/version)
  link [--apply] <prefix>...   Preview or apply owner linking and run renumbering
  <prefix> <role>              Set role for device matching fingerprint prefix
  <prefix> <role> "alias"      Set role and alias

Valid roles: user, beta, editor, admin

Environment:
  DATABASE_URL    PostgreSQL connection string (defaults to local Docker dev DB)

Examples:
  promote list
  promote a1b2c3d4 admin
  promote a1b2 editor "Seb's PC"
`)
}
