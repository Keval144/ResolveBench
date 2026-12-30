//go:build linux

package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// ensureLinuxElevation re-executes the current command via sudo when not root.
// It passes the absolute path to the running binary so sudo's secure_path cannot
// hide user-local installs (npm, go install, ~/.local/bin).
func ensureLinuxElevation() error {
	if os.Geteuid() == 0 {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("elevation required: resolve executable path: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	sudoPath, err := exec.LookPath("sudo")
	if err != nil {
		return fmt.Errorf("elevation required: sudo not found in PATH (run as root or install sudo)")
	}
	argv := append([]string{"sudo", "--", exe}, os.Args[1:]...)
	if err := syscall.Exec(sudoPath, argv, os.Environ()); err != nil {
		return fmt.Errorf("elevation required: exec sudo: %w", err)
	}
	return nil
}
