package commands

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/yororaji/driftline/src/internal/driftline"
)

func runInit(source driftline.SourceClient, opts InitOptions, stdout io.Writer) error {
	if err := driftline.ValidateRepository(opts.Repository); err != nil {
		return err
	}
	info, err := os.Stat(opts.TargetDir)
	if err != nil {
		return fmt.Errorf("pass an existing directory to --target-dir: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("pass a directory to --target-dir: %s", opts.TargetDir)
	}
	existing, err := driftline.LoadSyncManifest(opts.TargetDir)
	if err == nil {
		src := existing.Source
		if src.Repository != opts.Repository || (opts.Ref != "" && src.Ref != opts.Ref) {
			return fmt.Errorf("%s already uses %s (ref %q): omit --ref and use that repository, or choose another --target-dir", driftline.SyncManifestPath, src.Repository, src.Ref)
		}
		fmt.Fprintf(stdout, "no change: %s already initialized for %s (ref %q)\n", driftline.SyncManifestPath, src.Repository, src.Ref)
		return nil
	}
	if !errors.Is(err, driftline.ErrSyncManifestNotFound) {
		return fmt.Errorf("%w (repair %s or choose a different --target-dir)", err, driftline.SyncManifestPath)
	}

	ref := opts.Ref
	commit := ""
	if ref == "" {
		ref, commit, err = source.ResolveDefaultRef(opts.Repository)
		if err != nil {
			return err
		}
	} else {
		commit, err = source.ResolveRef(opts.Repository, ref)
		if err != nil {
			return fmt.Errorf("cannot resolve --ref %q: verify the ref and repository access or omit --ref: %w", ref, err)
		}
	}
	contractBytes, err := source.ReadFile(opts.Repository, commit, driftline.ContractPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("Contract not found: %s: %w", driftline.ContractPath, err)
		}
		return fmt.Errorf("read Contract %s: %w", driftline.ContractPath, err)
	}
	contract, err := driftline.LoadContractBytes(contractBytes)
	if err != nil {
		return err
	}
	syncManifest, err := driftline.SyncManifestFromContract(opts.Repository, ref, contract)
	if err != nil {
		return err
	}
	if err := driftline.AdoptInitialTargetRepository(driftline.InitialAdoptionOptions{
		Root:                        opts.TargetDir,
		Source:                      source,
		Repository:                  opts.Repository,
		Commit:                      commit,
		Contract:                    contract,
		SyncManifest:                syncManifest,
		AdoptExistingManagedTargets: opts.Force,
	}); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "created Sync manifest %s from %s@%s\n", driftline.SyncManifestPath, opts.Repository, commit)
	return nil
}
