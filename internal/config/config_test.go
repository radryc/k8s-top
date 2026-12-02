package config

import (
	"testing"
	"time"
)

func clearEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"OTEL_SERVICE_NAME", "K8S_TOP_OTEL_SERVICE_NAME",
		"K8S_TOP_CLUSTER_NAME", "KUBERNETES_CLUSTER_NAME",
		"K8S_TOP_KUBECONFIG",
		"OTEL_EXPORTER_OTLP_ENDPOINT", "K8S_TOP_OTEL_ENDPOINT",
		"OTEL_EXPORTER_OTLP_INSECURE", "K8S_TOP_OTEL_INSECURE",
		"K8S_TOP_POLL_INTERVAL", "K8S_TOP_OTEL_METRIC_INTERVAL",
		"HOSTNAME",
	} {
		t.Setenv(key, "")
	}
}

func TestLoadDefaults(t *testing.T) {
	clearEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ServiceName != defaultServiceName {
		t.Fatalf("ServiceName = %q, want %q", cfg.ServiceName, defaultServiceName)
	}
	if !cfg.OTLPInsecure {
		t.Fatal("OTLPInsecure should default to true")
	}
	if cfg.PollInterval != defaultPollInterval {
		t.Fatalf("PollInterval = %v, want %v", cfg.PollInterval, defaultPollInterval)
	}
	if cfg.MetricInterval != defaultMetricInterval {
		t.Fatalf("MetricInterval = %v, want %v", cfg.MetricInterval, defaultMetricInterval)
	}
	if cfg.Component == "" {
		t.Fatal("Component should not be empty")
	}
	if cfg.InstanceID != cfg.Component {
		t.Fatalf("InstanceID = %q, want component %q", cfg.InstanceID, cfg.Component)
	}
}

func TestLoadOverrides(t *testing.T) {
	clearEnv(t)
	t.Setenv("K8S_TOP_OTEL_SERVICE_NAME", "svc")
	t.Setenv("K8S_TOP_CLUSTER_NAME", "cluster-a")
	t.Setenv("K8S_TOP_KUBECONFIG", " /tmp/kubeconfig ")
	t.Setenv("K8S_TOP_OTEL_ENDPOINT", "collector:4317")
	t.Setenv("K8S_TOP_OTEL_INSECURE", "false")
	t.Setenv("K8S_TOP_POLL_INTERVAL", "2s")
	t.Setenv("K8S_TOP_OTEL_METRIC_INTERVAL", "5s")
	t.Setenv("HOSTNAME", "instance-1")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ServiceName != "svc" {
		t.Fatalf("ServiceName = %q", cfg.ServiceName)
	}
	if cfg.ClusterName != "cluster-a" {
		t.Fatalf("ClusterName = %q", cfg.ClusterName)
	}
	if cfg.Kubeconfig != "/tmp/kubeconfig" {
		t.Fatalf("Kubeconfig = %q", cfg.Kubeconfig)
	}
	if cfg.OTLPEndpoint != "collector:4317" {
		t.Fatalf("OTLPEndpoint = %q", cfg.OTLPEndpoint)
	}
	if cfg.OTLPInsecure {
		t.Fatal("OTLPInsecure should be false")
	}
	if cfg.PollInterval != 2*time.Second {
		t.Fatalf("PollInterval = %v", cfg.PollInterval)
	}
	if cfg.MetricInterval != 5*time.Second {
		t.Fatalf("MetricInterval = %v", cfg.MetricInterval)
	}
	if cfg.InstanceID != "instance-1" {
		t.Fatalf("InstanceID = %q", cfg.InstanceID)
	}
}

func TestLoadRejectsInvalidEnv(t *testing.T) {
	tests := []struct {
		name string
		key  string
		val  string
	}{
		{name: "insecure", key: "K8S_TOP_OTEL_INSECURE", val: "not-a-bool"},
		{name: "poll", key: "K8S_TOP_POLL_INTERVAL", val: "soon"},
		{name: "metric", key: "K8S_TOP_OTEL_METRIC_INTERVAL", val: "1 fortnite"},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			clearEnv(t)
			t.Setenv(tt.key, tt.val)
			if _, err := Load(); err == nil {
				t.Fatalf("Load accepted invalid %s=%q", tt.key, tt.val)
			}
		})
	}
}
