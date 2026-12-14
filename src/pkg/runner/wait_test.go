// SPDX-License-Identifier: Apache-2.0
// SPDX-FileCopyrightText: 2023-Present the Maru Authors

package runner

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/defenseunicorns/maru-runner/src/message"
	"github.com/defenseunicorns/maru-runner/src/pkg/variables"
	"github.com/defenseunicorns/maru-runner/src/types"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

func TestRunActionClusterWait(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	noProgress := message.NoProgress
	message.NoProgress = true
	t.Cleanup(func() { message.NoProgress = noProgress })
	var podGets, selectedLists, deleteGets atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api":
			fmt.Fprint(w, `{"kind":"APIVersions","versions":["v1"]}`)
		case "/apis":
			fmt.Fprint(w, `{"kind":"APIGroupList","groups":[]}`)
		case "/api/v1":
			fmt.Fprint(w, `{"kind":"APIResourceList","groupVersion":"v1","resources":[
				{"name":"pods","singularName":"pod","namespaced":true,"kind":"Pod","shortNames":["po"]},
				{"name":"namespaces","singularName":"namespace","kind":"Namespace","shortNames":["ns"]}
			]}`)
		case "/api/v1/namespaces/current/pods/example":
			attempt := podGets.Add(1)
			if attempt == 1 {
				writeNotFound(w)
				return
			}
			fmt.Fprintf(w, `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"example","generation":3},"status":{"conditions":[{"type":"Ready","status":"True","observedGeneration":%d}]}}`, attempt)
		case "/api/v1/namespaces/explicit/pods":
			if selector := r.URL.Query().Get("labelSelector"); selector != "app=example" {
				t.Errorf("label selector = %q, want app=example", selector)
			}
			attempt := selectedLists.Add(1)
			phase := "Running"
			if attempt == 1 {
				phase = "Pending"
			}
			fmt.Fprintf(w, `{"apiVersion":"v1","kind":"PodList","items":[{"metadata":{"name":"one"},"status":{"phase":"Running"}},{"metadata":{"name":"two"},"status":{"phase":%q}}]}`, phase)
		case "/api/v1/namespaces/explicit/pods/deleting":
			if deleteGets.Add(1) > 1 {
				writeNotFound(w)
				return
			}
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"deleting"}}`)
		case "/api/v1/namespaces/current":
			fmt.Fprint(w, `{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"current"}}`)
		default:
			t.Errorf("unexpected Kubernetes request: %s %s", r.Method, r.URL)
			writeNotFound(w)
		}
	}))
	t.Cleanup(server.Close)
	setTestKubeconfig(t, server.URL)

	for _, tc := range []struct {
		name    string
		cluster types.ActionWaitCluster
		probes  *atomic.Int32
		min     int32
	}{
		{"pod becomes ready", types.ActionWaitCluster{Kind: "po", Identifier: "example", Condition: "ready"}, &podGets, 3},
		{"all selected pods match JSONPath", types.ActionWaitCluster{Kind: "Pod", Identifier: "app=example", Namespace: "explicit", Condition: "'{.status.phase}'=Running"}, &selectedLists, 2},
		{"named pod is deleted", types.ActionWaitCluster{Kind: "pods", Identifier: "deleting", Namespace: "explicit", Condition: "delete"}, &deleteGets, 2},
		{"cluster-scoped namespace exists", types.ActionWaitCluster{Kind: "ns", Identifier: "current", Namespace: "ignored"}, nil, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			action := types.BaseAction[variables.ExtraVariableInfo]{
				Wait:            &types.ActionWait{Cluster: &tc.cluster},
				MaxTotalSeconds: IntPtr(6),
			}
			require.NoError(t, RunAction(&action, "", GetMaruVariableConfig(), false))
			if tc.probes != nil {
				require.GreaterOrEqual(t, tc.probes.Load(), tc.min)
			}
		})
	}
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

func writeNotFound(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNotFound)
	fmt.Fprint(w, `{"apiVersion":"v1","kind":"Status","status":"Failure","reason":"NotFound","code":404}`)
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
