package ha

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// SystemdController manages local user systemd units via `systemctl --user`.
type SystemdController struct{}

// NewSystemdController returns a ServiceController backed by user-level systemd.
func NewSystemdController() *SystemdController {
	return &SystemdController{}
}

func (c *SystemdController) Start(ctx context.Context, unit string) error {
	return c.run(ctx, "start", unit)
}

func (c *SystemdController) Stop(ctx context.Context, unit string) error {
	return c.run(ctx, "stop", unit)
}

func (c *SystemdController) Restart(ctx context.Context, unit string) error {
	return c.run(ctx, "restart", unit)
}

func (c *SystemdController) IsActive(ctx context.Context, unit string) (bool, error) {
	cmd := exec.CommandContext(ctx, "systemctl", "--user", "is-active", "--quiet", unit)
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() != 0 {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (c *SystemdController) run(ctx context.Context, action, unit string) error {
	if strings.TrimSpace(unit) == "" {
		return fmt.Errorf("systemd unit name is empty")
	}
	cmd := exec.CommandContext(ctx, "systemctl", "--user", action, unit)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("systemctl --user %s %s: %w (%s)", action, unit, err, strings.TrimSpace(out.String()))
	}
	return nil
}
