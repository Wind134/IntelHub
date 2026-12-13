package ha

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

var validSystemdUnitRe = regexp.MustCompile(`^[A-Za-z0-9@._-]{1,128}$`)

// shellSingleQuote safely wraps a remote POSIX shell argument in single quotes.
// Preserves a leading "~/" home prefix while strictly quoting the remainder.
func shellSingleQuote(s string) string {
	if s == "~" {
		return "$HOME"
	}
	if strings.HasPrefix(s, "~/") {
		rest := s[2:]
		return "$HOME/'" + strings.ReplaceAll(rest, "'", `'\''`) + "'"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func validateSystemdUnit(unit string) (string, error) {
	u := strings.TrimSpace(unit)
	if !validSystemdUnitRe.MatchString(u) {
		return "", fmt.Errorf("invalid systemd unit name: %q", unit)
	}
	return u, nil
}

// SSHFencer runs non-interactive SSH commands over wg0 to stop active primary writes.
type SSHFencer struct {
	Host          string
	User          string
	Port          int
	PrimaryUnit   string
	LitestreamSvc string
}

// NewSSHFencer constructs an SSH-based primary fencer.
func NewSSHFencer(host, user string, port int, primaryUnit, litestreamSvc string) *SSHFencer {
	if port <= 0 {
		port = 22
	}
	return &SSHFencer{
		Host:          strings.TrimSpace(host),
		User:          strings.TrimSpace(user),
		Port:          port,
		PrimaryUnit:   strings.TrimSpace(primaryUnit),
		LitestreamSvc: strings.TrimSpace(litestreamSvc),
	}
}

func (f *SSHFencer) target() string {
	if f.User != "" {
		return f.User + "@" + f.Host
	}
	return f.Host
}

func (f *SSHFencer) baseSSHArgs() []string {
	return []string{
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=5",
		"-o", "StrictHostKeyChecking=accept-new",
		"-p", strconv.Itoa(f.Port),
		f.target(),
	}
}

// RunCommand executes a shell command on the primary host over SSH.
func (f *SSHFencer) RunCommand(ctx context.Context, remoteCmd string) (string, error) {
	if strings.TrimSpace(f.Host) == "" {
		return "", fmt.Errorf("primary_ssh_host is empty")
	}
	args := append(f.baseSSHArgs(), remoteCmd)
	cmd := exec.CommandContext(ctx, "ssh", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

// CopyToPrimary uploads a local file onto the primary host using scp over wg0.
func (f *SSHFencer) CopyToPrimary(ctx context.Context, localPath, remotePath string) error {
	if strings.TrimSpace(f.Host) == "" {
		return fmt.Errorf("primary_ssh_host is empty")
	}
	args := []string{
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=5",
		"-o", "StrictHostKeyChecking=accept-new",
		"-P", strconv.Itoa(f.Port),
		localPath,
		fmt.Sprintf("%s:%s", f.target(), remotePath),
	}
	cmd := exec.CommandContext(ctx, "scp", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("scp %s -> %s: %w (%s)", localPath, remotePath, err, strings.TrimSpace(out.String()))
	}
	return nil
}

// FencePrimary stops primary write and replication services if SSH is reachable.
// When the primary host is unreachable, fencing reports Reachable=false so standby promotion may proceed.
func (f *SSHFencer) FencePrimary(ctx context.Context) (FenceResult, error) {
	if strings.TrimSpace(f.Host) == "" {
		return FenceResult{
			Reachable: false,
			Fenced:    false,
			Detail:    "primary_ssh_host not configured; skipping remote fence",
		}, nil
	}

	var units []string
	if strings.TrimSpace(f.PrimaryUnit) != "" {
		u, err := validateSystemdUnit(f.PrimaryUnit)
		if err != nil {
			return FenceResult{}, err
		}
		units = append(units, shellSingleQuote(u))
	}
	if strings.TrimSpace(f.LitestreamSvc) != "" {
		u, err := validateSystemdUnit(f.LitestreamSvc)
		if err != nil {
			return FenceResult{}, err
		}
		units = append(units, shellSingleQuote(u))
	}
	if len(units) == 0 {
		return FenceResult{Detail: "no primary units configured"}, nil
	}

	joined := strings.Join(units, " ")
	primaryQuoted := units[0]
	remoteCmd := fmt.Sprintf("systemctl --user stop %s 2>&1; echo __STATE__:$(systemctl --user is-active %s 2>&1 || true)", joined, primaryQuoted)
	out, err := f.RunCommand(ctx, remoteCmd)
	if err != nil {
		// Unreachable SSH (exit 255 or timeout) is expected when the primary node lost power or network.
		return FenceResult{
			Reachable: false,
			Fenced:    false,
			Detail:    fmt.Sprintf("primary unreachable over ssh (%v): %s", err, out),
		}, nil
	}

	idx := strings.LastIndex(out, "__STATE__:")
	state := ""
	if idx >= 0 {
		state = strings.TrimSpace(out[idx+len("__STATE__:"):])
	}
	if strings.HasPrefix(state, "active") {
		return FenceResult{
			Reachable: true,
			Fenced:    false,
			Detail:    out,
		}, fmt.Errorf("primary reachable via SSH and %s remained active (%s)", f.PrimaryUnit, out)
	}

	return FenceResult{
		Reachable: true,
		Fenced:    true,
		Detail:    fmt.Sprintf("stopped %s cleanly (state=%s)", joined, state),
	}, nil
}
