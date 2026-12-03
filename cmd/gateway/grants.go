package main

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/config"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// grantPreflightCommand prints what the module grant cutover changes and the
// digest that approves it. It only reads, so it also works beside a running
// Gateway of the previous release.
func grantPreflightCommand(env commandEnv, args []string) error {
	if len(args) != 0 {
		return errors.New("grant-preflight takes no arguments")
	}
	return withStore(env, false, func(_ config.Config, pool *pgxpool.Pool, _ *storage.Store) error {
		plan, err := storage.PreflightGrantCutover(env.ctx, pool)
		if err != nil {
			return err
		}
		writeGrantCutover(env.stdout, plan)
		if len(plan.Blocked) > 0 {
			return errors.New("grants block the cutover: correct them in the running release, then run the preflight again")
		}
		return nil
	})
}

// writeGrantCutover writes the report that the operator reviews. A plan holds no
// filter values, so the report cannot print one.
func writeGrantCutover(w io.Writer, plan storage.GrantCutover) {
	if plan.Applied {
		fmt.Fprintln(w, "The database already uses one level per module. Nothing needs approval.")
		return
	}
	fmt.Fprintf(w, "Grant rows in the old format: %d\n", plan.Rows)
	fmt.Fprintf(w, "Affected accounts: %s\n", strings.Join(plan.Accounts, ", "))
	section := func(title string, lines []string) {
		fmt.Fprintf(w, "\n%s: %d\n", title, len(lines))
		for _, line := range lines {
			fmt.Fprintf(w, "  - %s\n", line)
		}
	}
	section("Grants that block the cutover", lines(plan.Blocked, storage.GrantProblem.String))
	section("Access that credentials gain", lines(plan.Gains, func(gain storage.GrantGain) string {
		return fmt.Sprintf("%s: gains %s", gain.GrantRef, gain.Capability)
	}))
	section("Levels that the module does not offer", lines(plan.Caps, func(cap storage.GrantCap) string {
		if cap.To == "" {
			return fmt.Sprintf("%s: %s is removed", cap.GrantRef, cap.From)
		}
		return fmt.Sprintf("%s: %s becomes %s", cap.GrantRef, cap.From, cap.To)
	}))
	section("Fixed filters that stay", lines(plan.Filters, func(filter storage.GrantFilter) string {
		return fmt.Sprintf("%s: operation %q, parameters %s", filter.GrantRef, filter.Operation, strings.Join(filter.Parameters, ", "))
	}))
	switch {
	case len(plan.Blocked) > 0:
		fmt.Fprintln(w, "\nNo approval digest: grants block the cutover.")
	case plan.Rows == 0:
		fmt.Fprintf(w, "\nNo grant needs conversion. Start the Gateway without %s.\n", storage.GrantSnapshotVariable)
	default:
		fmt.Fprintf(w, "\nTo approve exactly these changes, set for the next start:\n%s=%s\n", storage.GrantSnapshotVariable, plan.Digest)
	}
}

func lines[T any](items []T, line func(T) string) []string {
	result := make([]string, len(items))
	for i, item := range items {
		result[i] = line(item)
	}
	return result
}
