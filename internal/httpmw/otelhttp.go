package httpmw

import (
	"errors"
	"net/http"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/dmotta/binance-mcp-go/internal/redact"
)

type otelTransport struct {
	next    http.RoundTripper
	tracer  trace.Tracer
	counter metric.Int64Counter
}

func NewOtelTransport(next http.RoundTripper) http.RoundTripper {
	tracer := otel.Tracer("binance-mcp/http")
	meter := otel.Meter("binance-mcp/http")
	counter, _ := meter.Int64Counter("http.client.requests",
		metric.WithDescription("Total outbound Binance API requests"),
	)
	return &otelTransport{next: next, tracer: tracer, counter: counter}
}

func (t *otelTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx, span := t.tracer.Start(req.Context(), "binance.http "+req.Method+" "+req.URL.Path,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("http.method", req.Method),
			// Redact the signed URL: the query string carries the request
			// signature (and could carry an apiKey), which must not be written
			// to the log file. OWASP A09:2021.
			attribute.String("http.url", redact.URL(req.URL.String())),
		),
	)
	defer span.End()

	req = req.WithContext(ctx)
	resp, err := t.next.RoundTrip(req)

	attrs := []attribute.KeyValue{
		attribute.String("http.method", req.Method),
	}

	if err != nil {
		// Record a redacted copy: a transport error can embed the full signed
		// request URL. The original err is still returned to the caller intact.
		safeErr := errors.New(redact.Error(err))
		span.RecordError(safeErr)
		span.SetStatus(codes.Error, safeErr.Error())
		attrs = append(attrs, attribute.String("http.status", "error"))
	} else {
		attrs = append(attrs, attribute.Int("http.status_code", resp.StatusCode))
		if resp.StatusCode >= 400 {
			span.SetStatus(codes.Error, http.StatusText(resp.StatusCode))
		} else {
			span.SetStatus(codes.Ok, "")
		}
	}

	t.counter.Add(ctx, 1, metric.WithAttributes(attrs...))
	return resp, err
}
