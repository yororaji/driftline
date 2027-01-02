package commands

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/yororaji/driftline/src/internal/driftline"
)

func runDiff(source driftline.SourceClient, opts TargetOptions, stdout, stderr io.Writer) error {
	plan, err := driftline.BuildPlan(driftline.PlanOptions{TargetDir: opts.TargetDir, Source: source})
	if err != nil {
		return err
	}
	for _, change := range sortedChanges(plan.Changes) {
		switch {
		case (change.Status == driftline.StatusAdd || change.Status == driftline.StatusUpdate) && change.WritesTarget:
			if err := printBytesDiff(stdout, stderr, change.SourceBytes, change.TargetPath, change.Status == driftline.StatusAdd); err != nil {
				return err
			}
		case change.Status != driftline.StatusSynced:
			printChange(stdout, change)
		}
	}
	if plan.GitIgnore != nil {
		if err := printGitIgnoreDiff(
			stdout, stderr,
			plan.GitIgnore.OriginalBytes,
			plan.GitIgnore.DesiredBytes,
			plan.GitIgnore.TargetMissing,
		); err != nil {
			return err
		}
	}
	if plan.HasDrift() {
		return errDrift
	}
	return nil
}

func printBytesDiff(w, stderr io.Writer, sourceBytes []byte, targetPath string, targetMissing bool) error {
	temp, err := os.CreateTemp("", "driftline-source-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(sourceBytes); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return printGitDiff(w, stderr, temp.Name(), targetPath, targetMissing)
}

func printGitIgnoreDiff(w, stderr io.Writer, originalBytes, desiredBytes []byte, targetMissing bool) error {
	tempDir, err := os.MkdirTemp("", "driftline-diff-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tempDir)

	originalPath := filepath.Join(tempDir, "original")
	desiredPath := filepath.Join(tempDir, "desired")
	if err := os.WriteFile(originalPath, originalBytes, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(desiredPath, desiredBytes, 0o600); err != nil {
		return err
	}

	left := "original"
	if targetMissing {
		left = os.DevNull
	}
	cmd := exec.Command("git", "diff", "--no-index", "--no-color", "--no-ext-diff", "--no-textconv", "--", left, "desired")
	cmd.Dir = tempDir
	data, err := gitDiffOutput(cmd, stderr)
	if err != nil {
		return err
	}
	_, err = w.Write(relabelGitIgnoreDiff(data, targetMissing))
	return err
}

func relabelGitIgnoreDiff(data []byte, targetMissing bool) []byte {
	var output bytes.Buffer
	inHunk := false
	for _, line := range bytes.SplitAfter(data, []byte("\n")) {
		if bytes.HasPrefix(line, []byte("@@ ")) {
			inHunk = true
		}
		if inHunk {
			output.Write(line)
			continue
		}
		switch {
		case bytes.HasPrefix(line, []byte("diff --git ")):
			fmt.Fprintf(&output, "diff --git a/%s b/%s\n", driftline.GitIgnorePath, driftline.GitIgnorePath)
		case bytes.HasPrefix(line, []byte("--- ")):
			if targetMissing {
				output.WriteString("--- /dev/null\n")
			} else {
				fmt.Fprintf(&output, "--- a/%s\n", driftline.GitIgnorePath)
			}
		case bytes.HasPrefix(line, []byte("+++ ")):
			fmt.Fprintf(&output, "+++ b/%s\n", driftline.GitIgnorePath)
		case bytes.HasPrefix(line, []byte("Binary files ")):
			if targetMissing {
				fmt.Fprintf(&output, "Binary files /dev/null and b/%s differ\n", driftline.GitIgnorePath)
			} else {
				fmt.Fprintf(&output, "Binary files a/%s and b/%s differ\n", driftline.GitIgnorePath, driftline.GitIgnorePath)
			}
		default:
			output.Write(line)
		}
	}
	return output.Bytes()
}

func printGitDiff(w, stderr io.Writer, sourcePath, targetPath string, targetMissing bool) error {
	left := targetPath
	if targetMissing {
		left = os.DevNull
	}
	cmd := exec.Command("git", "diff", "--no-index", "--", left, sourcePath)
	data, err := gitDiffOutput(cmd, stderr)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

func gitDiffOutput(cmd *exec.Cmd, stderr io.Writer) ([]byte, error) {
	cmd.Stderr = stderr
	data, err := cmd.Output()
	var exitErr *exec.ExitError
	if err == nil || (errors.As(err, &exitErr) && exitErr.ExitCode() == 1) {
		return data, nil
	}
	return nil, fmt.Errorf("run git diff: %w", err)
}
