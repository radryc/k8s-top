package main

import (
	"context"
	"testing"
	"time"

	"github.com/radryc/k8s-top/internal/scrape"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func TestClusterAttrs(t *testing.T) {
	t.Parallel()

	if attrs := clusterAttrs(""); attrs != nil {
		t.Fatalf("clusterAttrs(\"\") = %v, want nil", attrs)
	}
	attrs := clusterAttrs("cluster-a")
	if len(attrs) != 1 || string(attrs[0].Key) != "k8s.cluster.name" || attrs[0].Value.AsString() != "cluster-a" {
		t.Fatalf("unexpected cluster attrs: %v", attrs)
	}
}

func TestWithAttrs(t *testing.T) {
	t.Parallel()

	base := []attribute.KeyValue{attribute.String("a", "1")}
	got := withAttrs(base, attribute.String("b", "2"))
	if len(got) != 2 {
		t.Fatalf("withAttrs returned %d attrs", len(got))
	}
	if string(got[0].Key) != "a" || string(got[1].Key) != "b" {
		t.Fatalf("unexpected attrs order: %v", got)
	}
	// The original slice must not be mutated beyond its length.
	if len(base) != 1 {
		t.Fatalf("withAttrs mutated the base slice: %v", base)
	}
}

func TestWithGuardianAttrs(t *testing.T) {
	t.Parallel()

	base := []attribute.KeyValue{attribute.String("a", "1")}
	got := withGuardianAttrs(base, "part", "intent", "asset", "Compute")
	if len(got) != 6 {
		t.Fatalf("expected 6 attrs, got %v", got)
	}
	want := map[string]string{
		"guardian.partition":         "part",
		"guardian.target.partition":  "part",
		"guardian.target.intent":     "intent",
		"guardian.target.asset":      "asset",
		"guardian.target.asset.type": "Compute",
	}
	for _, attr := range got {
		key := string(attr.Key)
		if expected, ok := want[key]; ok {
			if attr.Value.AsString() != expected {
				t.Fatalf("attr %q = %q, want %q", key, attr.Value.AsString(), expected)
			}
			delete(want, key)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing attrs: %v", want)
	}

	if got := withGuardianAttrs(nil, "", "", "", ""); len(got) != 0 {
		t.Fatalf("empty guardian attrs = %v, want empty", got)
	}
}

func TestFormatContainerSample(t *testing.T) {
	t.Parallel()

	if got := formatContainerSample(nil, func(*scrape.ContainerSample) string { return "x" }); got != "none" {
		t.Fatalf("formatContainerSample(nil) = %q", got)
	}
	sample := &scrape.ContainerSample{Namespace: "ns", Pod: "pod", Container: "c", MemoryBytes: 1024}
	got := formatContainerSample(sample, func(s *scrape.ContainerSample) string { return formatBytes(s.MemoryBytes) })
	if got != "ns/pod/c=1.0KiB" {
		t.Fatalf("formatContainerSample = %q", got)
	}
}

func TestFormatBytes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   int64
		want string
	}{
		{0, "0B"},
		{512, "512B"},
		{1023, "1023B"},
		{1024, "1.0KiB"},
		{1536, "1.5KiB"},
		{1024 * 1024, "1.0MiB"},
		{1024 * 1024 * 1024, "1.0GiB"},
		{1024 * 1024 * 1024 * 1024, "1.0TiB"},
	}
	for _, tt := range tests {
		if got := formatBytes(tt.in); got != tt.want {
			t.Fatalf("formatBytes(%d) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestFormatMillicoresAndDefault(t *testing.T) {
	t.Parallel()

	if got := formatMillicores(250); got != "250m" {
		t.Fatalf("formatMillicores = %q", got)
	}
	if got := valueOrDefault("", "fallback"); got != "fallback" {
		t.Fatalf("valueOrDefault empty = %q", got)
	}
	if got := valueOrDefault("value", "fallback"); got != "value" {
		t.Fatalf("valueOrDefault value = %q", got)
	}
}

func TestRegisterMetrics(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	t.Cleanup(func() { otel.SetMeterProvider(sdkmetric.NewMeterProvider()) })

	state := &scrape.Store{}
	registration, inst, err := registerMetrics(state, "cluster-a")
	if err != nil {
		t.Fatalf("registerMetrics: %v", err)
	}
	if registration == nil || inst == nil {
		t.Fatal("registerMetrics returned nil values")
	}
	defer registration.Unregister()

	// A zero-value snapshot should not emit anything.
	ctx := context.Background()
	if err := reader.Collect(ctx, &metricdata.ResourceMetrics{}); err != nil {
		t.Fatalf("collect empty: %v", err)
	}

	state.Replace(scrape.Result{
		CollectedAt: time.Now().UTC(),
		PodSamples: []scrape.PodSample{{
			Namespace:         "ns",
			Pod:               "pod",
			CPUMilli:          100,
			MemoryBytes:       1024,
			GuardianPartition: "part",
		}},
		ContainerSamples: []scrape.ContainerSample{{
			Namespace:   "ns",
			Pod:         "pod",
			Container:   "c",
			CPUMilli:    100,
			MemoryBytes: 1024,
		}},
		Summary: scrape.Summary{ObservedPods: 1, ObservedContainers: 1},
	})
	if err := reader.Collect(ctx, &metricdata.ResourceMetrics{}); err != nil {
		t.Fatalf("collect populated: %v", err)
	}
}
