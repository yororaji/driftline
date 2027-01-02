package commands

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/yororaji/driftline/src/internal/driftline"
)

func runUpdate(source driftline.SourceClient, opts UpdateOptions, stdout io.Writer) error {
	if _, err := os.Lstat(filepath.Join(opts.TargetDir, driftline.AppliedPath)); err == nil {
		return errors.New("cannot run unpinned update with an applied record; use --commit")
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect applied record: %w (check the .driftline directory and permissions)", err)
	}
	plan, err := driftline.BuildPlan(driftline.PlanOptions{TargetDir: opts.TargetDir, Source: source, ForceKey: opts.ForceKey})
	if err != nil {
		return err
	}
	if plan.HasConflicts() {
		printPlan(stdout, plan)
		return errDrift
	}
	if err := (driftline.TargetRepository{Root: opts.TargetDir}).Apply(plan); err != nil {
		return err
	}
	printPlan(stdout, plan)
	return nil
}
