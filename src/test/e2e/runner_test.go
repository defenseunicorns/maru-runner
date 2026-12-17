// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2023-Present the Maru Authors

package test

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pterm/pterm"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

func TestTaskRunner(t *testing.T) {
	t.Log("E2E: Task Maru")

	t.Run("run action", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "action", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "specific test string")
	})

	t.Run("run cmd-set-variable", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "cmd-set-variable", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "I'm set from setVariables - unique-value")
		require.Contains(t, stdErr, "I'm set from a runner var - replaced")
	})
	t.Run("run default task", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "This is the default task")
	})

	t.Run("run default task when undefined", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "--file", "src/test/tasks/tasks-no-default.yaml")
		require.Error(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "task name default not found")
	})

	t.Run("run reference", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "reference", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "other-task")
	})

	t.Run("run recursive", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "recursive", "--file", "src/test/tasks/tasks.yaml")
		require.Error(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "task looping exceeded max configured task stack")
	})

	t.Run("run direct loop", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "direct-loop", "--file", "src/test/tasks/loop-task.yaml")
		require.Error(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "task looping exceeded max configured task stack")
	})

	t.Run("includes intentional task loop", func(t *testing.T) {
		t.Parallel()

		// get current git revision
		gitRev, err := e2e.GetGitRevision()
		if err != nil {
			return
		}
		setVar := fmt.Sprintf("GIT_REVISION=%s", gitRev)
		stdOut, stdErr, err := e2e.Maru("run", "include-loop", "--set", setVar, "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "9")
		require.Contains(t, stdErr, "0")
	})

	t.Run("run cmd-set-variable with --set", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "cmd-set-variable", "--set", "REPLACE_ME=replacedWith--setvar", "--set", "UNICORNS=defense", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "I'm set from a runner var - replacedWith--setvar")
		require.Contains(t, stdErr, "I'm set from a new --set var - defense")
	})

	t.Run("run cmd-set-variable automatic MARU variable is false if overridden in cmd", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "cmd-set-variable", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "I was changed on the command line - MARU=hello")
	})

	t.Run("run cmd-set-variable automatic MARU variable is true", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "cmd-set-variable", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "I'm set automatically - MARU=true")
	})

	t.Run("run cmd-set-variable automatic MARU variable is true even if set", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "cmd-set-variable", "--file", "src/test/tasks/tasks.yaml", "--set", "MARU=false")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "I'm set automatically - MARU=true")
	})

	t.Run("run remote-import", func(t *testing.T) {
		t.Parallel()

		// get current git revision
		gitRev, err := e2e.GetGitRevision()
		if err != nil {
			return
		}
		setVar := fmt.Sprintf("GIT_REVISION=%s", gitRev)
		stdOut, stdErr, err := e2e.Maru("run", "remote-import", "--set", setVar, "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "defenseunicorns is a pretty ok company")
	})

	t.Run("run remote-import back to local", func(t *testing.T) {
		t.Parallel()

		// get current git revision
		gitRev, err := e2e.GetGitRevision()
		if err != nil {
			return
		}
		setVar := fmt.Sprintf("GIT_REVISION=%s", gitRev)
		stdOut, stdErr, err := e2e.Maru("run", "remote-import-to-local", "--set", setVar, "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "baz")
	})

	t.Run("run remote-import gitlab", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "remote-gitlab:hello", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "hello")
		require.Contains(t, stdErr, "kitteh")
	})

	t.Run("run rerun-tasks", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "rerun-tasks", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
	})

	t.Run("run rerun-tasks-child", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "rerun-tasks-child", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
	})

	t.Run("run rerun-tasks-recursive", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "rerun-tasks-recursive", "--file", "src/test/tasks/tasks.yaml")
		require.Error(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "task looping exceeded max configured task stack")
	})

	t.Run("run interactive (with --no-progress)", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "interactive", "--file", "src/test/tasks/tasks.yaml", "--no-progress")
		require.NoError(t, err, stdOut, stdErr)
		// Ensure there are no extra chars that will interrupt interactive programs (i.e. a spinner) when --no-progress is set
		require.Contains(t, stdErr, "\033[G ⬒ Spinning...\033[G ⬔ Spinning...\033[G ◨ Spinning...")
	})

	t.Run("test includes paths", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "foobar", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "echo foo")
		require.Contains(t, stdErr, "echo bar")
	})

	t.Run("test action with multiple include tasks", func(t *testing.T) {
		t.Parallel()
		gitRev, err := e2e.GetGitRevision()
		if err != nil {
			return
		}
		setVar := fmt.Sprintf("GIT_REVISION=%s", gitRev)

		stdOut, stdErr, err := e2e.Maru("run", "more-foobar", "--set", setVar, "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "echo foo")
		require.Contains(t, stdErr, "echo bar")
		require.Contains(t, stdErr, "defenseunicorns is a pretty ok company")
	})

	t.Run("test action with multiple nested include tasks", func(t *testing.T) {
		t.Parallel()
		gitRev, err := e2e.GetGitRevision()
		if err != nil {
			return
		}
		setVar := fmt.Sprintf("GIT_REVISION=%s", gitRev)

		stdOut, stdErr, err := e2e.Maru("run", "extra-foobar", "--set", setVar, "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "echo foo")
		require.Contains(t, stdErr, "echo bar")
		require.Contains(t, stdErr, "defenseunicorns")
		require.Contains(t, stdErr, "defenseunicorns is a pretty ok company")
	})

	t.Run("test variable passing to included tasks", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "more-foo", "--set", "FOO_VAR=success", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "success")
		require.Contains(t, stdErr, "foo")
		require.Contains(t, stdErr, "bar")
		require.NotContains(t, stdErr, "default")
	})

	t.Run("run --list tasks", func(t *testing.T) {
		t.Parallel()
		gitRev, err := e2e.GetGitRevision()
		if err != nil {
			return
		}
		setVar := fmt.Sprintf("GIT_REVISION=%s", gitRev)

		stdOut, stdErr, err := e2e.Maru("run", "--list", setVar, "--file", "src/test/tasks/tasks.yaml")

		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdOut, "echo-env-var")
		require.Contains(t, stdOut, "Test that env vars take precedence")
		require.Contains(t, stdOut, "remote-import")
		require.Contains(t, stdOut, "action")
	})

	t.Run("run --list-all tasks", func(t *testing.T) {
		t.Parallel()
		gitRev, err := e2e.GetGitRevision()
		if err != nil {
			return
		}
		setVar := fmt.Sprintf("GIT_REVISION=%s", gitRev)

		stdOut, stdErr, err := e2e.Maru("run", "--list-all", "--set", setVar, "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdOut, "echo-env-var")
		require.Contains(t, stdOut, "Test that env vars take precedence")
		require.Contains(t, stdOut, "foo:foobar")
		require.Contains(t, stdOut, "remote:echo-var")
		require.Contains(t, stdOut, "remote-api:non-default")
	})

	t.Run("run --list=md tasks", func(t *testing.T) {
		t.Parallel()
		gitRev, err := e2e.GetGitRevision()
		if err != nil {
			return
		}
		setVar := fmt.Sprintf("GIT_REVISION=%s", gitRev)

		stdOut, stdErr, err := e2e.Maru("run", "--list=md", setVar, "--file", "src/test/tasks/tasks.yaml")

		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdOut, "|------|-------------|")
		require.Contains(t, stdOut, "echo-env-var")
		require.Contains(t, stdOut, "Test that env vars take precedence")
		require.Contains(t, stdOut, "remote-import")
		require.Contains(t, stdOut, "action")
	})

	t.Run("run --list-all=md tasks", func(t *testing.T) {
		t.Parallel()
		gitRev, err := e2e.GetGitRevision()
		if err != nil {
			return
		}
		setVar := fmt.Sprintf("GIT_REVISION=%s", gitRev)

		stdOut, stdErr, err := e2e.Maru("run", "--list-all=md", "--set", setVar, "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdOut, "|------|-------------|")
		require.Contains(t, stdOut, "echo-env-var")
		require.Contains(t, stdOut, "Test that env vars take precedence")
		require.Contains(t, stdOut, "foo:foobar")
		require.Contains(t, stdOut, "remote:echo-var")
	})

	t.Run("network wait", func(t *testing.T) {
		t.Parallel()

		emptyPath := t.TempDir()
		waitCommand := func(t *testing.T, task, address string, flags ...string) *exec.Cmd {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			t.Cleanup(cancel)
			args := []string{"run", task, "--file", "src/test/tasks/tasks.yaml", "--no-progress", "--with", "address=" + address}
			cmd := exec.CommandContext(ctx, e2e.MaruBinPath, append(args, flags...)...)
			// Only the CLI child gets an empty PATH, with neither Zarf nor kubectl.
			cmd.Env = append(cmd.Environ(), "PATH="+emptyPath)
			return cmd
		}

		t.Run("TCP succeeds", func(t *testing.T) {
			var listenConfig net.ListenConfig
			listener, err := listenConfig.Listen(t.Context(), "tcp4", "127.0.0.1:0")
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, listener.Close()) })

			output, err := waitCommand(t, "wait-success", listener.Addr().String(), "--with", "protocol=tcp").CombinedOutput()
			require.NoError(t, err, "%s", output)
			require.Contains(t, string(output), "succeeded")
		})

		for _, tc := range []struct {
			name   string
			status int
		}{
			{"HTTP 200 succeeds by default", http.StatusOK},
			{"HTTP 204 times out", http.StatusNoContent},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var probed atomic.Bool
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					probed.Store(true)
					w.WriteHeader(tc.status)
				}))
				t.Cleanup(server.Close)

				// With no status code in the task, only HTTP 200 satisfies the wait.
				if tc.status == http.StatusOK {
					output, err := waitCommand(t, "wait-success", server.URL, "--with", "protocol=http").CombinedOutput()
					require.NoError(t, err, "%s", output)
					require.Contains(t, string(output), "succeeded")
				} else {
					cmd := waitCommand(t, "wait-fail", server.URL)
					start := time.Now()
					output, err := cmd.CombinedOutput()
					var exitErr *exec.ExitError
					require.ErrorAs(t, err, &exitErr, "%s", output)
					require.True(t, exitErr.Exited(), "Maru must report its own timeout")
					require.Contains(t, string(output), "timed out after 1 seconds")
					require.GreaterOrEqual(t, time.Since(start), time.Second)
				}
				require.True(t, probed.Load(), "Maru did not reach the loopback HTTP server")
			})
		}
	})

	t.Run("wait proxy", func(t *testing.T) {
		t.Parallel()

		const destination = "http://wait-target.invalid"
		const unusableProxy = "http://127.0.0.1:0"
		responses := map[string]string{
			"/ready":  `{}`,
			"/api":    `{"kind":"APIVersions","versions":["v1"]}`,
			"/apis":   `{"kind":"APIGroupList","groups":[]}`,
			"/api/v1": `{"kind":"APIResourceList","groupVersion":"v1","resources":[{"name":"configmaps","singularName":"configmap","namespaced":true,"kind":"ConfigMap"}]}`,
			"/api/v1/namespaces/default/configmaps/wait-target": `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"wait-target","namespace":"default"}}`,
		}
		var proxied atomic.Int32
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || !strings.HasPrefix(r.RequestURI, destination+"/") {
				t.Errorf("proxy got %s %q, want an absolute GET to %s", r.Method, r.RequestURI, destination)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if body, ok := responses[r.URL.Path]; ok {
				proxied.Add(1)
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, body)
				return
			}
			http.NotFound(w, r)
		}))
		t.Cleanup(proxy.Close)

		for _, tc := range []struct{ name, task, kubeProxy string }{
			{"HTTP uses envPath", "wait-proxy", ""},
			{"cluster uses envPath", "wait-cluster-proxy", ""},
			{"cluster honors kubeconfig proxy-url", "wait-cluster-proxy", proxy.URL},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				require.NoError(t, os.CopyFS(dir, os.DirFS("src/test/tasks/wait-proxy")))
				taskProxy := proxy.URL
				if tc.kubeProxy != "" {
					taskProxy = unusableProxy
				}
				kubeconfig := filepath.Join(dir, "kubeconfig")
				if tc.task == "wait-cluster-proxy" {
					require.NoError(t, clientcmd.WriteToFile(clientcmdapi.Config{
						Clusters:       map[string]*clientcmdapi.Cluster{"test": {Server: destination, ProxyURL: tc.kubeProxy}},
						Contexts:       map[string]*clientcmdapi.Context{"test": {Cluster: "test"}},
						CurrentContext: "test",
					}, kubeconfig))
				}
				require.NoError(t, os.WriteFile(filepath.Join(dir, "proxy.env"), []byte("HTTP_PROXY="+taskProxy+"\nKUBECONFIG="+kubeconfig+"\n"), 0o600))

				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, e2e.MaruBinPath, "run", tc.task, "--file", filepath.Join(dir, "tasks.yaml"), "--no-progress")
				// If the configured proxy is ignored, the child still dials only loopback.
				cmd.Env = []string{"HOME=" + dir, "PATH=" + dir, "HTTP_PROXY=" + unusableProxy}
				before := proxied.Load()
				output, err := cmd.CombinedOutput()
				require.NoError(t, err, "%s", output)
				require.Greater(t, proxied.Load(), before, "Maru did not reach the configured proxy")
			})
		}
	})

	t.Run("cluster wait", func(t *testing.T) {
		t.Parallel()

		const deploymentPath = "/apis/apps/v1/namespaces/wait-smoke/deployments/wait-target"
		const fakeAuthorization = "Bearer maru-fake-plugin"
		appsV1 := metav1.GroupVersionForDiscovery{GroupVersion: "apps/v1", Version: "v1"}
		responses := map[string]any{
			"/api": metav1.APIVersions{TypeMeta: metav1.TypeMeta{Kind: "APIVersions"}},
			"/apis": metav1.APIGroupList{
				TypeMeta: metav1.TypeMeta{Kind: "APIGroupList"},
				Groups:   []metav1.APIGroup{{Name: "apps", Versions: []metav1.GroupVersionForDiscovery{appsV1}, PreferredVersion: appsV1}},
			},
			"/apis/apps/v1": metav1.APIResourceList{
				TypeMeta:     metav1.TypeMeta{Kind: "APIResourceList"},
				GroupVersion: "apps/v1",
				APIResources: []metav1.APIResource{{Name: "deployments", SingularName: "deployment", Namespaced: true, Kind: "Deployment", ShortNames: []string{"deploy"}}},
			},
		}
		var requests, deploymentGets atomic.Int32
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			if r.Header.Get("Authorization") != fakeAuthorization {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			response, ok := responses[r.URL.Path]
			if r.Method != http.MethodGet || (!ok && r.URL.Path != deploymentPath) {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == deploymentPath {
				updated, reason := 2, "NewReplicaSetAvailable"
				// Old replicas keep Available=True while the first rollout probe is still progressing.
				if deploymentGets.Add(1) == 1 {
					updated, reason = 1, "ReplicaSetUpdated"
				}
				response = json.RawMessage(fmt.Sprintf(`{
					"apiVersion":"apps/v1", "kind":"Deployment",
					"metadata":{"name":"wait-target", "namespace":"wait-smoke", "generation":2},
					"spec":{"replicas":2},
					"status":{"observedGeneration":2, "replicas":2, "readyReplicas":2, "availableReplicas":2, "updatedReplicas":%d,
						"conditions":[{"type":"Available", "status":"True"}, {"type":"Progressing", "status":"True", "reason":%q}]}
				}`, updated, reason))
			}
			if err := json.NewEncoder(w).Encode(response); err != nil {
				t.Errorf("encode Kubernetes response for %s: %v", r.URL.Path, err)
			}
		}))
		t.Cleanup(server.Close)

		configDir := t.TempDir()
		kubeconfig := filepath.Join(configDir, "kubeconfig")
		badConfig := filepath.Join(configDir, "bad-kubeconfig")
		require.NoError(t, os.WriteFile(badConfig, []byte("not a kubeconfig\n"), 0o600))
		kubeConfig := clientcmdapi.Config{
			Clusters: map[string]*clientcmdapi.Cluster{"test": {
				Server:                   server.URL,
				CertificateAuthorityData: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}),
			}},
			AuthInfos: map[string]*clientcmdapi.AuthInfo{"test": {Exec: &clientcmdapi.ExecConfig{
				Command:         "/bin/sh",
				APIVersion:      "client.authentication.k8s.io/v1",
				InteractiveMode: clientcmdapi.NeverExecInteractiveMode,
				Args:            []string{"-c", `printf '{"apiVersion":"client.authentication.k8s.io/v1","kind":"ExecCredential","status":{"token":"%s-%s"}}\n' "$WAIT_EXEC_TOKEN" "$WAIT_EXEC_SOURCE"`},
				Env:             []clientcmdapi.ExecEnvVar{{Name: "WAIT_EXEC_SOURCE", Value: "plugin"}},
			}}},
			Contexts:       map[string]*clientcmdapi.Context{"test": {Cluster: "test", AuthInfo: "test", Namespace: "wait-smoke"}},
			CurrentContext: "test",
		}
		require.NoError(t, clientcmd.WriteToFile(kubeConfig, kubeconfig))

		emptyPath := t.TempDir()
		runWait := func(t *testing.T, flags ...string) (string, error) {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			args := []string{"run", "wait-cluster", "--file", "src/test/tasks/tasks.yaml", "--no-progress", "--set", "WAIT_KUBECONFIG=" + kubeconfig}
			cmd := exec.CommandContext(ctx, e2e.MaruBinPath, append(args, flags...)...)
			// No ambient cluster credentials, kubeconfig fallback, kubectl, or Zarf.
			cmd.Env = []string{"HOME=" + emptyPath, "PATH=" + emptyPath, "KUBECONFIG=" + badConfig}
			output, err := cmd.CombinedOutput()
			return string(output), err
		}
		t.Run("uses action env for exec auth and waits for rollout by default", func(t *testing.T) {
			output, err := runWait(t, "--with", "name=wait-target")
			require.NoError(t, err, "%s", output)
			require.Contains(t, output, "succeeded")
			require.GreaterOrEqual(t, deploymentGets.Load(), int32(2), "Maru succeeded before fetching the fully rolled out Deployment")
		})
		t.Run("rejects a template-empty name before discovery", func(t *testing.T) {
			before := requests.Load()
			output, err := runWait(t)
			require.Error(t, err, "%s", output)
			// The CLI can wrap the diagnostic across colorized lines.
			message := strings.Join(strings.Fields(pterm.RemoveColorFromString(output)), " ")
			require.Contains(t, message, "cluster wait requires a resource name or label selector")
			require.Equal(t, before, requests.Load(), "invalid wait reached the Kubernetes API")
		})
	})

	t.Run("test task to load env vars using the envPath key", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "env-from-file", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "not-a-secret")
		require.Contains(t, stdErr, "3000")
		require.Contains(t, stdErr, "$env/**/*var with#special%chars!")
		require.Contains(t, stdErr, "env var from calling task - not-a-secret")
		require.Contains(t, stdErr, "overwritten env var - 8080")
	})

	t.Run("test that setting dir from a variable is processed correctly", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "file-and-dir", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "SECRET_KEY=not-a-secret")
	})

	t.Run("test that setting an env var from a variable is processed correctly", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "env-templating", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "hello-replaced")
	})

	t.Run("test that env vars get used for variables that do not have a default set", func(t *testing.T) {
		t.Parallel()
		os.Setenv("MARU_LOG_LEVEL", "debug")
		os.Setenv("MARU_TO_BE_OVERWRITTEN", "env-var")
		stdOut, stdErr, err := e2e.Maru("run", "echo-env-var", "--file", "src/test/tasks/tasks.yaml")
		os.Unsetenv("MARU_LOG_LEVEL")
		os.Unsetenv("MARU_TO_BE_OVERWRITTEN")
		require.NoError(t, err, stdOut, stdErr)
		require.NotContains(t, stdErr, "default")
		require.Contains(t, stdErr, "env-var")
		require.Contains(t, stdErr, "DEBUG")
	})

	t.Run("test calling an included task directly", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "foo:foobar", "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "echo foo")
		require.Contains(t, stdErr, "echo bar")
	})

	t.Run("test calling a remote included task directly", func(t *testing.T) {
		t.Parallel()
		gitRev, err := e2e.GetGitRevision()
		if err != nil {
			return
		}
		setVar := fmt.Sprintf("GIT_REVISION=%s", gitRev)
		stdOut, stdErr, err := e2e.Maru("run", "remote:echo-var", "--set", setVar, "--file", "src/test/tasks/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "defenseunicorns is a pretty ok company")
	})

	// Conditional Tests
	t.Run("test calling a task with false conditional cmd comparing variables", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "false-conditional-with-var-cmd", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "Skipping action false-conditional-with-var-cmd")
	})

	t.Run("test calling a task with true conditional cmd comparing variables", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "true-conditional-with-var-cmd", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "This should run because .variables.BAR = default-value")
	})

	t.Run("test calling a task with cmd no conditional", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "empty-conditional-cmd", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "This should run because there is no condition")
	})

	t.Run("test calling a task with false conditional comparing variables", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "false-conditional-task", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "Skipping action included-task")
	})

	t.Run("test calling a task with true conditional comparing variables", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "true-conditional-task", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "Task called successfully")
	})

	t.Run("test calling a task with no conditional comparing variables", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "empty-conditional-task", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "Task called successfully")
	})

	t.Run("test calling a task with nested true conditional comparing variables and inputs", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "true-conditional-nested-task-comp-var-inputs", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "input val equals 5 and variable VAL1 equals 5")
	})
	t.Run("test calling a task with nested false conditional comparing variables and inputs", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "false-conditional-nested-task-comp-var-inputs", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "Skipping action included-task-with-inputs")
	})

	t.Run("test calling a task with nested task true conditional comparing variables and inputs", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "true-conditional-nested-nested-task-comp-var-inputs", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "Task called successfully")
	})
	t.Run("test calling a task with nested task false conditional comparing variables and inputs", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "false-conditional-nested-nested-task-comp-var-inputs", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "Skipping action included-task")
	})

	t.Run("test calling a task with nested task calling a task with true conditional comparing variables and inputs", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "true-conditional-nested-nested-nested-task-comp-var-inputs", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "Completed \"echo \\\"input val2 equals 5 and variable VAL1 equals 5\\\"\"")
	})
	t.Run("test calling a task with nested task calling a task with false conditional comparing variables and inputs", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "false-conditional-nested-nested-nested-task-comp-var-inputs", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "Skipping action \"echo \\\"input val2 equals 7 and variable VAL1 equals 5\\\"\"")
	})

	t.Run("test calling a task with nested task calling a task with old style var as input true conditional comparing variables and inputs", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "true-condition-var-as-input-original-syntax-nested-nested-with-comp", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "Completed \"echo \\\"input val2 equals 5 and variable VAL1 equals 5\\\"\"")
	})

	t.Run("test calling a task with nested task calling a task with new style var as input true conditional comparing variables and inputs", func(t *testing.T) {
		t.Parallel()
		stdOut, stdErr, err := e2e.Maru("run", "true-condition-var-as-input-new-syntax-nested-nested-with-comp", "--file", "src/test/tasks/conditionals/tasks.yaml")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "Completed \"echo \\\"input val2 equals 5 and variable VAL1 equals 5\\\"\"")
	})

	t.Run("run successful pattern", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "--file", "src/test/tasks/more-tasks/pattern.yaml", "--set", "HELLO=HELLO")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "HELLO")
	})

	t.Run("run unsuccessful pattern", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "--file", "src/test/tasks/more-tasks/pattern.yaml", "--set", "HELLO=HI")
		require.Error(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "\"HELLO\" does not match pattern \"^HELLO$\"")
	})

	t.Run("dry run", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "--dry-run", "--file", "src/test/tasks/tasks.yaml", "env-from-file")
		require.NoError(t, err, stdOut, stdErr)
		require.Contains(t, stdOut, "echo env var from calling task - $SECRET_KEY")
	})

	t.Run("redefined include", func(t *testing.T) {
		t.Parallel()

		stdOut, stdErr, err := e2e.Maru("run", "--file", "src/test/tasks/redefined-include.yaml")
		require.Error(t, err, stdOut, stdErr)
		require.Contains(t, stdErr, "task include \"foo\" attempted to be redefined")
	})
}
