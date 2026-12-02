package scrape

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	apiV1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"
	metricsclient "k8s.io/metrics/pkg/client/clientset/versioned"
	clientV1beta1 "k8s.io/metrics/pkg/client/clientset/versioned/typed/metrics/v1beta1"
)

type fakePodMetrics struct {
	clientV1beta1.PodMetricsInterface
	list      *apiV1beta1.PodMetricsList
	err       error
	namespace string
}

func (f *fakePodMetrics) List(_ context.Context, _ metav1.ListOptions) (*apiV1beta1.PodMetricsList, error) {
	return f.list, f.err
}

type fakeMetricsV1beta1 struct {
	clientV1beta1.MetricsV1beta1Interface
	pods *fakePodMetrics
}

func (f *fakeMetricsV1beta1) PodMetricses(namespace string) clientV1beta1.PodMetricsInterface {
	f.pods.namespace = namespace
	return f.pods
}

type fakeClient struct {
	metricsclient.Interface
	beta *fakeMetricsV1beta1
}

func (f *fakeClient) MetricsV1beta1() clientV1beta1.MetricsV1beta1Interface {
	return f.beta
}

func newFakeScraper(list *apiV1beta1.PodMetricsList, err error) *Scraper {
	return &Scraper{
		metricsClient: &fakeClient{
			beta: &fakeMetricsV1beta1{
				pods: &fakePodMetrics{list: list, err: err},
			},
		},
	}
}

func newPodMetrics(namespace, pod string, labels map[string]string, containers ...apiV1beta1.ContainerMetrics) apiV1beta1.PodMetrics {
	return apiV1beta1.PodMetrics{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: pod, Labels: labels},
		Containers: containers,
	}
}

func container(name, cpu, memory string) apiV1beta1.ContainerMetrics {
	return apiV1beta1.ContainerMetrics{
		Name: name,
		Usage: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse(cpu),
			corev1.ResourceMemory: resource.MustParse(memory),
		},
	}
}

func TestCollect(t *testing.T) {
	scraper := newFakeScraper(&apiV1beta1.PodMetricsList{
		Items: []apiV1beta1.PodMetrics{
			newPodMetrics("b", "pod2", map[string]string{
				"guardian.partition": "part-a",
				"guardian.intent":    "intent-b",
				"guardian.asset":     "asset-c",
				"guardian.type":      "Compute",
			},
				container("c1", "200m", "128Mi"),
				container("c2", "50m", "32Mi"),
			),
			newPodMetrics("a", "pod1", nil,
				container("c1", "100m", "256Mi"),
			),
		},
	}, nil)

	result, err := scraper.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}

	if result.CollectedAt.IsZero() {
		t.Fatal("CollectedAt was not set")
	}
	if result.Summary.ObservedNamespaces != 2 {
		t.Fatalf("ObservedNamespaces = %d, want 2", result.Summary.ObservedNamespaces)
	}
	if result.Summary.ObservedPods != 2 {
		t.Fatalf("ObservedPods = %d, want 2", result.Summary.ObservedPods)
	}
	if result.Summary.ObservedContainers != 3 {
		t.Fatalf("ObservedContainers = %d, want 3", result.Summary.ObservedContainers)
	}

	// Pods are sorted by namespace then name.
	if len(result.PodSamples) != 2 {
		t.Fatalf("PodSamples = %d, want 2", len(result.PodSamples))
	}
	if result.PodSamples[0].Namespace != "a" || result.PodSamples[0].Pod != "pod1" {
		t.Fatalf("unexpected first pod: %+v", result.PodSamples[0])
	}
	pod2 := result.PodSamples[1]
	if pod2.CPUMilli != 250 || pod2.MemoryBytes != 160*1024*1024 {
		t.Fatalf("pod2 totals = cpu %d mem %d", pod2.CPUMilli, pod2.MemoryBytes)
	}
	if pod2.ContainerCount != 2 {
		t.Fatalf("pod2 ContainerCount = %d", pod2.ContainerCount)
	}
	if pod2.GuardianAssetType != "Compute" {
		t.Fatalf("guardian.type fallback not applied: %+v", pod2)
	}

	if len(result.ContainerSamples) != 3 {
		t.Fatalf("ContainerSamples = %d, want 3", len(result.ContainerSamples))
	}
	if result.ContainerSamples[0].Namespace != "a" || result.ContainerSamples[0].Pod != "pod1" {
		t.Fatalf("unexpected first container: %+v", result.ContainerSamples[0])
	}
	if result.ContainerSamples[1].Container != "c1" || result.ContainerSamples[2].Container != "c2" {
		t.Fatalf("containers not sorted: %+v", result.ContainerSamples)
	}

	if result.Summary.TopCPUContainer == nil || result.Summary.TopCPUContainer.CPUMilli != 200 {
		t.Fatalf("TopCPUContainer = %+v", result.Summary.TopCPUContainer)
	}
	if result.Summary.TopMemoryContainer == nil || result.Summary.TopMemoryContainer.MemoryBytes != 256*1024*1024 {
		t.Fatalf("TopMemoryContainer = %+v", result.Summary.TopMemoryContainer)
	}
}

func TestCollectEmptyList(t *testing.T) {
	scraper := newFakeScraper(&apiV1beta1.PodMetricsList{}, nil)

	result, err := scraper.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if result.Summary.ObservedPods != 0 || result.Summary.ObservedContainers != 0 {
		t.Fatalf("unexpected summary: %+v", result.Summary)
	}
	if result.Summary.TopCPUContainer != nil || result.Summary.TopMemoryContainer != nil {
		t.Fatalf("expected nil top containers: %+v", result.Summary)
	}
}

func TestCollectPropagatesClientError(t *testing.T) {
	wantErr := errors.New("boom")
	scraper := newFakeScraper(nil, wantErr)

	if _, err := scraper.Collect(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("Collect error = %v, want %v", err, wantErr)
	}
}

func TestCollectRequestsAllNamespaces(t *testing.T) {
	scraper := newFakeScraper(&apiV1beta1.PodMetricsList{}, nil)
	if _, err := scraper.Collect(context.Background()); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	fake := scraper.metricsClient.(*fakeClient)
	if fake.beta.pods.namespace != metav1.NamespaceAll {
		t.Fatalf("namespace = %q, want %q", fake.beta.pods.namespace, metav1.NamespaceAll)
	}
}

func TestStoreReplaceAndSnapshot(t *testing.T) {
	store := &Store{}
	if snapshot := store.Snapshot(); !snapshot.CollectedAt.IsZero() {
		t.Fatalf("fresh store snapshot = %+v", snapshot)
	}

	want := Result{
		CollectedAt: time.Now().UTC(),
		PodSamples:  []PodSample{{Namespace: "a", Pod: "p"}},
		Summary:     Summary{ObservedPods: 1},
	}
	store.Replace(want)
	got := store.Snapshot()
	if !got.CollectedAt.Equal(want.CollectedAt) || len(got.PodSamples) != 1 || got.Summary.ObservedPods != 1 {
		t.Fatalf("Snapshot = %+v, want %+v", got, want)
	}
}

func TestNewRejectsInvalidKubeconfig(t *testing.T) {
	if _, err := New("/does/not/exist/kubeconfig"); err == nil {
		t.Fatal("New accepted a nonexistent kubeconfig path")
	}
}

func TestNewWithKubeconfigFile(t *testing.T) {
	path := writeKubeconfig(t)
	scraper, err := New(path)
	if err != nil {
		t.Fatalf("New(kubeconfig): %v", err)
	}
	if scraper == nil || scraper.metricsClient == nil {
		t.Fatal("New returned an incomplete scraper")
	}
}

func TestNewWithDefaultKubeconfig(t *testing.T) {
	path := writeKubeconfig(t)
	t.Setenv("KUBECONFIG", path)
	scraper, err := New("")
	if err != nil {
		t.Fatalf("New(default kubeconfig): %v", err)
	}
	if scraper == nil || scraper.metricsClient == nil {
		t.Fatal("New returned an incomplete scraper")
	}
}

func TestLoadRestConfigRejectsMalformedKubeconfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(path, []byte("not: [valid"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(path); err == nil {
		t.Fatal("New accepted a malformed kubeconfig")
	}
}

func writeKubeconfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	body := `apiVersion: v1
kind: Config
clusters:
  - name: test
    cluster:
      server: https://127.0.0.1:6443
      insecure-skip-tls-verify: true
contexts:
  - name: test
    context:
      cluster: test
      user: test
current-context: test
users:
  - name: test
    user:
      token: test-token
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
