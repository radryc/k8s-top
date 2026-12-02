package telemetry

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/radryc/k8s-top/internal/buildinfo"
	"go.opentelemetry.io/otel/attribute"
	apilog "go.opentelemetry.io/otel/log"
)

func TestNormalizeEndpoint(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "whitespace", in: "   ", want: ""},
		{name: "plain hostport", in: "collector:4317", want: "collector:4317"},
		{name: "http scheme stripped", in: "http://collector:4317", want: "collector:4317"},
		{name: "https scheme stripped", in: "https://collector.example.com:443", want: "collector.example.com:443"},
		{name: "trims surrounding space", in: "  http://collector:4317  ", want: "collector:4317"},
		{name: "non-http scheme kept", in: "grpc://collector:4317", want: "grpc://collector:4317"},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := normalizeEndpoint(tt.in); got != tt.want {
				t.Fatalf("normalizeEndpoint(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSeverityText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in   apilog.Severity
		want string
	}{
		{apilog.SeverityDebug, "DEBUG"},
		{apilog.SeverityInfo, "INFO"},
		{apilog.SeverityWarn, "WARN"},
		{apilog.SeverityError, "ERROR"},
		{apilog.SeverityFatal, "UNSPECIFIED"},
	}

	for _, tt := range tests {
		if got := severityText(tt.in); got != tt.want {
			t.Fatalf("severityText(%v) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestBuildResourceAttributes(t *testing.T) {
	originalCommit := buildinfo.Commit
	t.Cleanup(func() { buildinfo.Commit = originalCommit })

	buildinfo.Commit = "unknown"
	attrs := buildResourceAttributes(Config{
		ServiceName: "k8s-top-test",
		Component:   "k8s-top",
		InstanceID:  "instance-1",
	})
	if len(attrs) != 5 {
		t.Fatalf("expected 5 attributes, got %d: %v", len(attrs), attrs)
	}
	assertAttr(t, attrs, "service.name", "k8s-top-test")
	assertAttr(t, attrs, "service.instance.id", "instance-1")
	assertAttr(t, attrs, "guardian.component", "k8s-top")
	assertAttr(t, attrs, "vcs.revision", "unknown")

	attrs = buildResourceAttributes(Config{ServiceName: "k8s-top-test", ClusterName: "cluster-a"})
	if len(attrs) != 7 {
		t.Fatalf("expected 7 attributes with cluster and commit, got %d: %v", len(attrs), attrs)
	}
	assertAttr(t, attrs, "k8s.cluster.name", "cluster-a")
	assertAttr(t, attrs, "guardian.cluster", "cluster-a")
}

func assertAttr(t *testing.T, attrs []attribute.KeyValue, key, want string) {
	t.Helper()
	for _, attr := range attrs {
		if string(attr.Key) == key {
			if attr.Value.AsString() != want {
				t.Fatalf("attribute %q = %q, want %q", key, attr.Value.AsString(), want)
			}
			return
		}
	}
	t.Fatalf("attribute %q not found in %v", key, attrs)
}

func TestSetupWithoutEndpointIsDisabled(t *testing.T) {
	handle, err := Setup(context.Background(), Config{})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if handle.Enabled() {
		t.Fatal("handle without endpoint should be disabled")
	}
	if err := handle.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown of disabled handle: %v", err)
	}

	var nilHandle *Handle
	if nilHandle.Enabled() {
		t.Fatal("nil handle should not be enabled")
	}
	if err := nilHandle.Shutdown(context.Background()); err != nil {
		t.Fatalf("nil Shutdown: %v", err)
	}
}

func TestSetupWithEndpointEnablesProviders(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	handle, err := Setup(ctx, Config{
		Endpoint:       "http://127.0.0.1:1",
		ServiceName:    "k8s-top-test",
		Component:      "k8s-top",
		InstanceID:     "test-1",
		Insecure:       true,
		MetricInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("Setup: %v", err)
	}
	if !handle.Enabled() {
		t.Fatal("handle with endpoint should be enabled")
	}

	EmitInfo(ctx, "k8s-top/test", "info")
	EmitWarn(ctx, "k8s-top/test", "warn")
	EmitError(ctx, "k8s-top/test", "error")

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer shutdownCancel()
	_ = handle.Shutdown(shutdownCtx)
}

func TestEmitWithoutProviderIsSafe(t *testing.T) {
	t.Parallel()

	EmitInfo(context.Background(), "scope", "info")
	EmitWarn(context.Background(), "scope", "warn")
	EmitError(context.Background(), "scope", "error")
}

func TestStdLogWriterBuffersPartialLines(t *testing.T) {
	t.Parallel()

	var got []string
	writer := &stdLogWriter{
		scope: "test",
		emit: func(_ context.Context, scope string, _ apilog.Severity, message string) {
			if scope != "test" {
				t.Fatalf("unexpected scope %q", scope)
			}
			got = append(got, message)
		},
	}

	if n, err := writer.Write([]byte("partial ")); err != nil || n != len("partial ") {
		t.Fatalf("Write partial = (%d, %v)", n, err)
	}
	if len(got) != 0 {
		t.Fatalf("expected no emission before newline, got %v", got)
	}

	if _, err := writer.Write([]byte("line\nsecond\n\nthird")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	want := []string{"partial line", "second"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("emitted %v, want %v", got, want)
	}

	if _, err := writer.Write([]byte("\n")); err != nil {
		t.Fatalf("Write final newline: %v", err)
	}
	want = append(want, "third")
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("emitted %v, want %v", got, want)
	}
}

func TestStdLogWriterElidesEmptyLines(t *testing.T) {
	t.Parallel()

	var emitted int
	writer := &stdLogWriter{
		scope: "test",
		emit: func(context.Context, string, apilog.Severity, string) {
			emitted++
		},
	}
	if _, err := writer.Write([]byte("\n \n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if emitted != 0 {
		t.Fatalf("expected empty lines to be skipped, emitted %d", emitted)
	}
}

func TestNewStdLogWriterWritesWithoutProvider(t *testing.T) {
	t.Parallel()

	writer := NewStdLogWriter("k8s-top/test")
	if _, err := writer.Write([]byte("hello\n")); err != nil {
		t.Fatalf("Write: %v", err)
	}
}

func TestSeverityForLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		line string
		want apilog.Severity
	}{
		{line: "an error occurred", want: apilog.SeverityError},
		{line: "fatal: boom", want: apilog.SeverityError},
		{line: "warning: slow", want: apilog.SeverityWarn},
		{line: "debug detail", want: apilog.SeverityDebug},
		{line: "all good", want: apilog.SeverityInfo},
	}

	for _, tt := range tests {
		if got := severityForLine(tt.line); got != tt.want {
			t.Fatalf("severityForLine(%q) = %v, want %v", tt.line, got, tt.want)
		}
	}
}
