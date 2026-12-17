// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2023-Present the Maru Authors

package runner

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/defenseunicorns/maru-runner/src/message"
	"github.com/defenseunicorns/maru-runner/src/pkg/variables"
	"github.com/defenseunicorns/maru-runner/src/types"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

// resourceStub implements only the reads used by a wait; all other methods fail if called.
type resourceStub struct {
	dynamic.ResourceInterface

	objects map[string]*unstructured.Unstructured
}

func (s resourceStub) Get(_ context.Context, name string, _ metav1.GetOptions, _ ...string) (*unstructured.Unstructured, error) {
	if obj, ok := s.objects[name]; ok {
		return obj, nil
	}
	return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
}

func (s resourceStub) List(_ context.Context, opts metav1.ListOptions) (*unstructured.UnstructuredList, error) {
	selector, err := labels.Parse(opts.LabelSelector)
	if err != nil {
		return nil, err
	}
	list := &unstructured.UnstructuredList{}
	for _, obj := range s.objects {
		if selector.Matches(labels.Set(obj.GetLabels())) {
			list.Items = append(list.Items, *obj)
		}
	}
	return list, nil
}

func TestProbeResource(t *testing.T) {
	pods := resourceStub{objects: make(map[string]*unstructured.Unstructured)}

	assertProbe := func(identifier, condition string, deleting, want bool) {
		t.Helper()
		check, err := resourceCondition(condition)
		require.NoError(t, err)
		met, err := probeResource(t.Context(), pods, identifier, deleting, check)
		require.NoError(t, err)
		require.Equal(t, want, met, "%s %s", identifier, condition)
	}
	newPod := func(name, app, phase string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Pod",
			"metadata": map[string]any{
				"name":   name,
				"labels": map[string]any{"app": app},
			},
			"status": map[string]any{"phase": phase},
		}}
	}

	assertProbe("one", "exists", false, false)
	assertProbe("app=example", "exists", false, false)
	pods.objects["one"] = newPod("one", "example", "Running")
	assertProbe("one", "exists", false, true)
	assertProbe("one", "delete", true, false)

	pods.objects["two"] = newPod("two", "example", "Pending")
	pods.objects["unrelated"] = newPod("unrelated", "other", "Pending")
	const running = "'{.status.phase}'=Running"
	assertProbe("app=example", running, false, false)
	pods.objects["two"] = newPod("two", "example", "Running")
	assertProbe("app=example", running, false, true)

	delete(pods.objects, "one")
	assertProbe("one", "delete", true, true)
}

func TestResourceConditionReady(t *testing.T) {
	check, err := resourceCondition("ready")
	require.NoError(t, err)
	for _, tc := range []struct {
		name     string
		status   string
		observed int64
		want     bool
	}{
		{"unready", "False", 3, false},
		{"stale ready", "True", 2, false},
		{"ready", "True", 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj := &unstructured.Unstructured{Object: map[string]any{
				"metadata": map[string]any{"generation": int64(3)},
				"status": map[string]any{"conditions": []any{map[string]any{
					"type":               "Ready",
					"status":             tc.status,
					"observedGeneration": tc.observed,
				}}},
			}}
			met, err := check(obj)
			require.NoError(t, err)
			require.Equal(t, tc.want, met)
		})
	}
}

func TestDefaultClusterCondition(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata":   map[string]any{"name": "example"},
		"status":     map[string]any{"phase": "Pending"},
	}}
	ready, err := resourceCondition("")
	require.NoError(t, err)
	met, err := ready(obj)
	require.NoError(t, err)
	require.False(t, met)

	exists, err := resourceCondition("exists")
	require.NoError(t, err)
	met, err = exists(obj)
	require.NoError(t, err)
	require.True(t, met, "an explicit existence wait does not check readiness")

	require.NoError(t, unstructured.SetNestedSlice(obj.Object, []any{map[string]any{
		"type": "Stalled", "status": "True", "message": "cannot reconcile",
	}}, "status", "conditions"))
	_, err = ready(obj)
	require.ErrorContains(t, err, `Pod "example" failed`)
}

func TestRunActionClusterWaitTimeout(t *testing.T) {
	noProgress := message.NoProgress
	message.NoProgress = true
	t.Cleanup(func() { message.NoProgress = noProgress })
	var started atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		started.Store(true)
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	setTestKubeconfig(t, server.URL)
	action := types.BaseAction[variables.ExtraVariableInfo]{
		Wait:            &types.ActionWait{Cluster: &types.ActionWaitCluster{Kind: "Pod", Identifier: "example"}},
		MaxTotalSeconds: IntPtr(1),
	}
	err := RunAction(&action, "", GetMaruVariableConfig(), false)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorContains(t, err, "timed out after 1 seconds")
	require.True(t, started.Load())
}

func TestWaitForNetworkFollowsRedirects(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ready", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	plain := httptest.NewServer(mux)
	t.Cleanup(plain.Close)
	tls := httptest.NewTLSServer(mux)
	t.Cleanup(tls.Close)
	mux.HandleFunc("/to-http", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/ready", http.StatusFound)
	})
	mux.HandleFunc("/to-https", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, tls.URL+"/ready", http.StatusFound)
	})

	// Trust the fixture certificate without changing production TLS verification.
	transport := http.DefaultTransport
	http.DefaultTransport = tls.Client().Transport
	t.Cleanup(func() { http.DefaultTransport = transport })
	for _, tc := range []struct{ protocol, address string }{
		{"http", plain.URL + "/to-https"},
		{"https", tls.URL + "/to-http"},
	} {
		t.Run(tc.protocol, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			require.NoError(t, waitForNetwork(ctx, types.ActionWaitNetwork{
				Protocol: tc.protocol,
				Address:  tc.address,
				Code:     http.StatusNoContent,
			}, nil))
		})
	}
}

func TestWaitProxyHonorsTaskOverrides(t *testing.T) {
	t.Setenv("NO_PROXY", "*")
	t.Setenv("HTTPS_PROXY", "http://ambient-https-proxy.invalid:80")
	proxy := waitProxy([]string{
		"HTTP_PROXY=http://obsolete.invalid:80",
		"HTTP_PROXY=http://http-proxy.invalid:80",
		"HTTPS_PROXY=",
		"https_proxy=http://https-proxy.invalid:80",
		"NO_PROXY=direct.invalid",
		"REQUEST_METHOD=",
	})
	for _, tc := range []struct{ address, host string }{
		{"http://proxied.invalid", "http-proxy.invalid"},
		{"https://proxied.invalid", "https-proxy.invalid"},
		{"http://direct.invalid", ""},
	} {
		t.Run(tc.address, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tc.address, nil)
			require.NoError(t, err)
			u, err := proxy(req)
			require.NoError(t, err)
			if tc.host == "" {
				require.Nil(t, u)
				return
			}
			require.NotNil(t, u)
			require.Equal(t, tc.host, u.Hostname())
		})
	}
}

func TestRunWaitExpiredDeadline(t *testing.T) {
	noProgress := message.NoProgress
	message.NoProgress = true
	t.Cleanup(func() { message.NoProgress = noProgress })
	var probed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		probed.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	action := types.ActionWait{Network: &types.ActionWaitNetwork{Protocol: "http", Address: server.URL}}
	for _, seconds := range []int{0, -1} {
		require.ErrorIs(t, runWait(action, "network endpoint", &seconds, nil), context.DeadlineExceeded, "maxTotalSeconds: %d", seconds)
	}
	require.False(t, probed.Load(), "an expired wait should not probe the endpoint")
}

func setTestKubeconfig(t *testing.T, serverURL string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	config := clientcmdapi.Config{
		Clusters:       map[string]*clientcmdapi.Cluster{"test": {Server: serverURL}},
		Contexts:       map[string]*clientcmdapi.Context{"test": {Cluster: "test", Namespace: "current"}},
		CurrentContext: "test",
	}
	require.NoError(t, clientcmd.WriteToFile(config, path))
	t.Setenv("KUBECONFIG", path)
}
