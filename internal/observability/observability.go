package observability

import (
	"context"
	"log/slog"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/stdout/stdoutmetric"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.21.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/dmotta/binance-mcp-go/internal/version"
)

type ShutdownFunc func(ctx context.Context) error

type Providers struct {
	Logger        *slog.Logger
	TracerProvider trace.TracerProvider
	MeterProvider  metric.MeterProvider
	Shutdown       ShutdownFunc
	logFile        *os.File
}

func Init(ctx context.Context, logFilePath string) (*Providers, error) {
	logFile, err := os.OpenFile(logFilePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	// The 0o600 mode above only applies when the file is created. A
	// pre-existing log (e.g. LOG_FILE pointing at a world-readable file) keeps
	// its old mode, and this log holds the trade audit trail. Tighten it.
	// OWASP MCP01:2025 / MCP08:2025.
	if err := logFile.Chmod(0o600); err != nil {
		logFile.Close()
		return nil, err
	}
	logger := slog.New(slog.NewJSONHandler(logFile, &slog.HandlerOptions{Level: slog.LevelInfo}))

	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceName("binance-mcp"),
			semconv.ServiceVersion(version.Version),
		),
	)
	if err != nil {
		logFile.Close()
		return nil, err
	}

	traceExporter, err := stdouttrace.New(stdouttrace.WithWriter(logFile), stdouttrace.WithPrettyPrint())
	if err != nil {
		logFile.Close()
		return nil, err
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(traceExporter),
		sdktrace.WithResource(res),
	)
	otel.SetTracerProvider(tp)

	metricExporter, err := stdoutmetric.New(stdoutmetric.WithWriter(logFile))
	if err != nil {
		_ = tp.Shutdown(ctx)
		logFile.Close()
		return nil, err
	}
	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metricExporter)),
		sdkmetric.WithResource(res),
	)
	otel.SetMeterProvider(mp)

	shutdown := func(ctx context.Context) error {
		_ = tp.Shutdown(ctx)
		_ = mp.Shutdown(ctx)
		return logFile.Close()
	}

	return &Providers{
		Logger:        logger,
		TracerProvider: tp,
		MeterProvider:  mp,
		Shutdown:       shutdown,
		logFile:        logFile,
	}, nil
}
