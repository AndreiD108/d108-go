// Package otelres builds the OTel resource tracing and metrics share, and holds their common
// on/off switch and default endpoint.
package otelres

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"syscall"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"

	"github.com/AndreiD108/d108-go/identity"
	"github.com/AndreiD108/d108-go/logging"
)

// EndpointVar is the OTLP endpoint as a URL; unset or empty, the exporters send to
// DefaultEndpoint.
const EndpointVar = "OTEL_EXPORTER_OTLP_ENDPOINT"

// DisabledVar set to "true" (any case) keeps both SDKs no-ops.
const DisabledVar = "OTEL_SDK_DISABLED"

// DefaultEndpoint is the local agent: OTLP over HTTP on the port registered for it.
const DefaultEndpoint = "http://127.0.0.1:4318"

// Enabled reports whether the SDKs run: always, unless DisabledVar is "true".
func Enabled() bool { return !strings.EqualFold(strings.TrimSpace(os.Getenv(DisabledVar)), "true") }

// DefaultURL returns DefaultEndpoint's URL for signal ("traces", "metrics") when neither
// EndpointVar nor the signal's own OTEL_EXPORTER_OTLP_<SIGNAL>_ENDPOINT is set, else "": an
// exporter option would override those variables.
func DefaultURL(signal string) string {
	if os.Getenv(EndpointVar) != "" || os.Getenv("OTEL_EXPORTER_OTLP_"+strings.ToUpper(signal)+"_ENDPOINT") != "" {
		return ""
	}
	return DefaultEndpoint + "/v1/" + signal
}

// Endpoint names where signal's exporter sends, for doctor, and the variable that says so ("" for
// DefaultEndpoint): OTEL_EXPORTER_OTLP_<SIGNAL>_ENDPOINT as is, else EndpointVar's value.
func Endpoint(signal string) (endpoint, source string) {
	own := "OTEL_EXPORTER_OTLP_" + strings.ToUpper(signal) + "_ENDPOINT"
	if v := os.Getenv(own); v != "" {
		return v, own
	}
	if v := os.Getenv(EndpointVar); v != "" {
		return v, EndpointVar
	}
	return DefaultEndpoint, ""
}

// New returns the resource for id: service.name, service.version, service.instance.id and
// process.pid over the SDK's defaults (telemetry.sdk.*, OTEL_RESOURCE_ATTRIBUTES).
func New(id identity.Identity) *resource.Resource {
	// Schemaless, so the merge keeps the SDK's schema URL instead of failing on a mismatch.
	own := resource.NewSchemaless(
		semconv.ServiceName(id.Name),
		semconv.ServiceVersion(id.Version),
		semconv.ServiceInstanceID(id.InstanceID),
		semconv.ProcessPID(id.PID),
	)
	res, err := resource.Merge(resource.Default(), own)
	if err != nil {
		return own
	}
	return res
}

// SetErrorHandler sends the SDK's own errors (an export that failed) to the logger in ctx as
// WARN lines instead of the SDK's stderr print. A refused connection while both signals use
// DefaultEndpoint is a DEBUG line: a machine without an agent is normal.
func SetErrorHandler(ctx context.Context) {
	log := logging.FromContext(ctx)
	quietRefused := DefaultURL("traces") != "" && DefaultURL("metrics") != ""
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		level := slog.LevelWarn
		if quietRefused && errors.Is(err, syscall.ECONNREFUSED) {
			level = slog.LevelDebug
		}
		log.LogAttrs(context.Background(), level, "otel sdk error", slog.Any("error", err))
	}))
}
