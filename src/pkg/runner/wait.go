// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2023-Present the Maru Authors

package runner

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/defenseunicorns/maru-runner/src/message"
	"github.com/defenseunicorns/maru-runner/src/types"
	"k8s.io/apimachinery/pkg/util/wait"
)

const waitInterval = time.Second

func describeWait(action types.ActionWait) (string, error) {
	switch {
	case action.Cluster != nil && action.Network == nil:
		c := action.Cluster
		target := c.Kind
		if c.Identifier != "" {
			target += " " + c.Identifier
		}
		if c.Namespace != "" {
			target += " in namespace " + c.Namespace
		}
		return "cluster " + target + ": " + clusterCondition(c.Condition), nil
	case action.Network != nil && action.Cluster == nil:
		n := action.Network
		return fmt.Sprintf("network %s %s", strings.ToLower(n.Protocol), n.Address), nil
	default:
		return "", errors.New("wait action requires exactly one of cluster or network")
	}
}

func runWait(action types.ActionWait, description string, maxTotalSeconds *int, kubeconfig *string) error {
	seconds := 300
	if maxTotalSeconds != nil {
		seconds = *maxTotalSeconds
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(seconds)*time.Second)
	defer cancel()
	spinner := message.NewProgressSpinner("Waiting for %q (timeout: %ds)", description, seconds)

	var err error
	if action.Cluster != nil {
		err = waitForCluster(ctx, *action.Cluster, kubeconfig)
	} else {
		err = waitForNetwork(ctx, *action.Network)
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = fmt.Errorf("wait for %q timed out after %d seconds: %w", description, seconds, err)
		} else {
			err = fmt.Errorf("wait for %q: %w", description, err)
		}
		spinner.Failf("Wait for %q failed", description)
		return err
	}
	spinner.Successf("Wait for %q succeeded", description)
	return nil
}

func waitForNetwork(ctx context.Context, action types.ActionWaitNetwork) error {
	protocol := strings.ToLower(action.Protocol)
	switch protocol {
	case "tcp":
		if _, port, err := net.SplitHostPort(action.Address); err != nil || port == "" {
			return errors.New("TCP wait requires a host:port address")
		}
		dialer := net.Dialer{Timeout: waitInterval}
		return wait.PollUntilContextCancel(ctx, waitInterval, true, func(ctx context.Context) (bool, error) {
			conn, err := dialer.DialContext(ctx, "tcp", action.Address)
			if err != nil {
				return false, nil // The endpoint may not be listening yet.
			}
			return true, conn.Close()
		})
	case "http", "https":
		code := action.Code
		if code == 0 {
			code = http.StatusOK
		}
		if code < 100 || code > 599 {
			return fmt.Errorf("invalid HTTP status code %d", code)
		}
		address := action.Address
		if !strings.Contains(address, "://") {
			address = protocol + "://" + address
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return err
		}
		if req.URL.Scheme != protocol || req.URL.Hostname() == "" {
			return fmt.Errorf("expected a %s address", protocol)
		}
		client := &http.Client{Timeout: waitInterval}
		return wait.PollUntilContextCancel(ctx, waitInterval, true, func(context.Context) (bool, error) {
			resp, err := client.Do(req)
			if err != nil {
				return false, nil // The endpoint may not be serving yet.
			}
			return resp.StatusCode == code, resp.Body.Close()
		})
	default:
		return fmt.Errorf("unsupported wait protocol %q", action.Protocol)
	}
}
