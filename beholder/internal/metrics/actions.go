// SPDX-License-Identifier: MIT

package metrics

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var unitNamePattern = regexp.MustCompile(`^[A-Za-z0-9@._:-]+$`)

// DockerAction starts, stops or restarts a container through the Docker API.
func DockerAction(ctx context.Context, socket, id, action string) error {
	switch action {
	case "start", "stop", "restart":
	default:
		return fmt.Errorf("unsupported docker action %q", action)
	}
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("container id is empty")
	}
	d := newDockerCollector(socket)
	if d.client == nil {
		return fmt.Errorf("docker socket not configured")
	}

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	d.ensureAPIVersion(ctx)

	path := "/containers/" + url.PathEscape(id) + "/" + action
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		"http://docker"+d.requestPath(path),
		nil,
	)
	if err != nil {
		return err
	}
	response, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	// 304 means the container is already in the requested state.
	if response.StatusCode == http.StatusNoContent ||
		response.StatusCode == http.StatusOK ||
		response.StatusCode == http.StatusNotModified {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
	return fmt.Errorf(
		"docker %s %s: %s: %s",
		action,
		id,
		response.Status,
		strings.TrimSpace(string(body)),
	)
}

// ServiceAction runs systemctl for an allowlisted unit.
func ServiceAction(ctx context.Context, name, action string) error {
	switch action {
	case "start", "stop", "restart":
	default:
		return fmt.Errorf("unsupported service action %q", action)
	}
	name = strings.TrimSpace(name)
	if !unitNamePattern.MatchString(name) {
		return fmt.Errorf("invalid unit name %q", name)
	}

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "systemctl", action, name).CombinedOutput()
	if err != nil {
		return fmt.Errorf(
			"systemctl %s %s: %s: %w",
			action,
			name,
			strings.TrimSpace(string(output)),
			err,
		)
	}
	return nil
}

// ServiceLogs returns recent journal lines for a unit.
func ServiceLogs(ctx context.Context, name string, lines int) (string, error) {
	name = strings.TrimSpace(name)
	if !unitNamePattern.MatchString(name) {
		return "", fmt.Errorf("invalid unit name %q", name)
	}
	if lines <= 0 {
		lines = 200
	}
	if lines > 2000 {
		lines = 2000
	}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(
		ctx,
		"journalctl",
		"-u",
		name,
		"-n",
		strconv.Itoa(lines),
		"--no-pager",
		"-o",
		"short-iso",
	).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf(
			"journalctl -u %s: %s: %w",
			name,
			strings.TrimSpace(string(output)),
			err,
		)
	}
	return string(output), nil
}
