package modbus

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestReadReportsInterruption(t *testing.T) {
	client := &modbusClient{cfg: &Config{Timeout: time.Second}, metrics: []Metric{{}}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := client.Read(ctx)
	require.ErrorIs(t, err, context.Canceled)

	expired, cancelTimeout := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancelTimeout()
	_, err = client.Read(expired)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

type pollResult struct {
	data Measurements
	err  error
}

func (p pollResult) Read(context.Context) (Measurements, error) { return p.data, p.err }

func TestMeasureInterruptedPoll(t *testing.T) {
	attr := Pair[Attribute]{Field: Attribute{Field: Field{Name: "station"}}, Value: "septic"}
	reading := Pair[Metric]{Field: Metric{Field: Field{Name: "flow"}, Kind: "gauge"}, Value: uint16(7)}
	for _, tc := range []struct {
		name        string
		poll        pollResult
		wantBatches int
		wantErrors  int
	}{
		{"shutdown before first read", pollResult{err: context.Canceled}, 0, 0},
		{"timeout after attributes", pollResult{Measurements{A: []Pair[Attribute]{attr}}, context.DeadlineExceeded}, 0, 1},
		{"shutdown after a metric", pollResult{Measurements{M: []Pair[Metric]{reading}}, context.Canceled}, 1, 0},
		{"timeout after a metric", pollResult{Measurements{M: []Pair[Metric]{reading}}, context.DeadlineExceeded}, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var batches []pmetric.Metrics
			sink, err := consumer.NewMetrics(func(_ context.Context, md pmetric.Metrics) error {
				batches = append(batches, md)
				return nil
			})
			require.NoError(t, err)
			core, logs := observer.New(zap.ErrorLevel)
			r := modbusReceiver{cfg: &Config{Prefix: "orenco"}, client: tc.poll, nextConsumer: sink}
			r.settings.Logger = zap.New(core)
			r.measure(t.Context())

			require.Len(t, batches, tc.wantBatches)
			require.Equal(t, tc.wantErrors, logs.Len())
			if tc.wantBatches != 0 {
				require.Equal(t, 1, batches[0].DataPointCount())
				point := batches[0].ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Gauge().DataPoints().At(0)
				require.NotZero(t, point.Timestamp())
				require.EqualValues(t, 7, point.IntValue())
			}
		})
	}
}
