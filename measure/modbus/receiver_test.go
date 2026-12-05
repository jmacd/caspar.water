package modbus

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/simonvetter/modbus"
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

func TestPollContinuesPastIllegalAddresses(t *testing.T) {
	badAttr := Attribute{Field: Field{Name: "station", Range: "input", Base: 10}}
	badMetric := Metric{Field: Field{Name: "missing", Range: "holding", Base: 20}}
	goodMetric := Metric{Field: Field{Name: "flow", Range: "holding", Base: 30}}
	client := &modbusClient{
		cfg:     &Config{Timeout: time.Second},
		attrs:   []Attribute{badAttr},
		metrics: []Metric{badMetric, goodMetric},
		logger:  zap.NewNop(),
	}
	var reads []uint16
	busy := true
	data, err := client.poll(t.Context(), func(_ context.Context, f Field) (interface{}, error) {
		reads = append(reads, f.Base)
		require.LessOrEqual(t, len(reads), 4, "illegal addresses must not be retried in this poll")
		if f.Base != goodMetric.Base {
			return nil, fmt.Errorf("device response: %w", modbus.ErrIllegalDataAddress)
		}
		if busy {
			busy = false
			return nil, modbus.ErrServerDeviceBusy
		}
		return uint16(7), nil
	})
	require.ErrorIs(t, err, modbus.ErrIllegalDataAddress)
	require.ErrorContains(t, err, `"station" (input base 10)`)
	require.ErrorContains(t, err, `"missing" (holding base 20)`)
	require.Equal(t, []uint16{10, 20, 30, 30}, reads)
	require.Empty(t, data.A)
	require.Equal(t, []Pair[Metric]{{Field: goodMetric, Value: uint16(7)}}, data.M)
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
		{"shutdown after rejected address", pollResult{Measurements{M: []Pair[Metric]{reading}}, errors.Join(modbus.ErrIllegalDataAddress, context.Canceled)}, 1, 1},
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
