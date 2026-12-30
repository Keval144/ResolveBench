//go:build !linux && !windows

package osnet

import (
	"context"
	"fmt"
	"runtime"
)

// InspectState returns a safe dry-run placeholder on non-Linux/Windows platforms.
func InspectState(_ context.Context, _ CmdRunner) StateSnapshot {
	return StateSnapshot{
		OS:       runtime.GOOS,
		Backend:  "unsupported",
		Warnings: []string{fmt.Sprintf("Automated apply is currently implemented for Linux and Windows (detected %s) — dry-run diagnostics still work!", runtime.GOOS)},
	}
}

func applyOneChange(_ context.Context, _ *StateSnapshot, ch NetworkChange, _ CmdRunner) ChangeResult {
	return ChangeResult{
		Kind:  ch.Kind,
		Title: ch.Title,
		Error: fmt.Sprintf("auto-apply unsupported on %s", runtime.GOOS),
	}
}

func RestoreSnapshotWithRunner(_ context.Context, _ *StateSnapshot, _ CmdRunner) error {
	return fmt.Errorf("rollback unsupported on %s", runtime.GOOS)
}
