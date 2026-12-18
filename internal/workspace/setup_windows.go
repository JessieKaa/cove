//go:build windows

package workspace

import (
	"fmt"
	"os/exec"
)

// Fail closed until process-tree termination can be guaranteed on Windows.
func configureSetupProcess(cmd *exec.Cmd) error {
	return fmt.Errorf("manual setup is not supported on Windows")
}
