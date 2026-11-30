package modbus

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/receiver"
	"go.uber.org/zap"
)

type measurementReader interface {
	Read(context.Context) (Measurements, error)
}

type modbusReceiver struct {
	cfg          *Config
	settings     receiver.Settings
	cancel       context.CancelFunc
	wg           sync.WaitGroup
	client       measurementReader
	nextConsumer consumer.Metrics

	lock  sync.Mutex
	start map[string]pcommon.Timestamp
}

func newModbusReceiver(cfg *Config, set receiver.Settings, nextConsumer consumer.Metrics) (*modbusReceiver, error) {
	client, err := New(cfg, cfg.Attributes, cfg.Metrics, set.Logger)
	if err != nil {
		return nil, err
	}
	r := &modbusReceiver{
		cfg:          cfg,
		settings:     set,
		start:        map[string]pcommon.Timestamp{},
		nextConsumer: nextConsumer,
		client:       client,
	}
	return r, nil
}

// Start runs.
func (r *modbusReceiver) Start(_ context.Context, host component.Host) error {
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.wg.Add(1)
	go r.run(ctx)
	return nil
}

func (r *modbusReceiver) run(ctx context.Context) {
	defer r.wg.Done()

	// Send an initial masurement immediately.
	r.measure(ctx)

	ticker := time.NewTicker(r.cfg.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			break
		}
		r.measure(ctx)
	}
}

func (r *modbusReceiver) measure(ctx context.Context) {
	ts := pcommon.NewTimestampFromTime(time.Now())
	data, err := r.client.Read(ctx)
	// A plain cancellation is normal shutdown; joined errors include rejected fields.
	if err != nil && err != context.Canceled {
		r.settings.Logger.Error("read modbus device", zap.String("device", r.cfg.URL), zap.Int("metrics_read", len(data.M)), zap.Error(err))
	}
	// Scope attributes alone have no sample timestamp. Only send completed metric reads.
	if len(data.M) == 0 {
		return
	}

	md := pmetric.NewMetrics()
	rm := md.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()
	sm.Scope().SetName("modbus")

	attrs := sm.Scope().Attributes()

	for _, ma := range data.A {
		switch t := ma.Value.(type) {
		case uint32:
			attrs.PutInt(r.cfg.Prefix+"_"+ma.Field.Name, int64(t))
		case float32:
			attrs.PutDouble(r.cfg.Prefix+"_"+ma.Field.Name, float64(t))
		case string:
			attrs.PutStr(r.cfg.Prefix+"_"+ma.Field.Name, t)
		default:
			r.settings.TelemetrySettings.Logger.Error("unhandled attribute type")
		}
	}

	for _, ma := range data.M {
		m := sm.Metrics().AppendEmpty()
		m.SetName(r.cfg.Prefix + "_" + ma.Field.Name)
		m.SetUnit(ma.Field.Unit)
		var pt pmetric.NumberDataPoint
		if ma.Field.Kind == "gauge" {
			m.SetEmptyGauge()
			gp := m.Gauge()
			pt = gp.DataPoints().AppendEmpty()
			pt.SetTimestamp(ts)
		} else if ma.Field.Kind == "counter" {
			m.SetEmptySum()
			sp := m.Sum()
			sp.SetIsMonotonic(true)
			sp.SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
			pt = sp.DataPoints().AppendEmpty()
			pt.SetTimestamp(ts)
			pt.SetStartTimestamp(r.startFor(ma.Field.Name, ts))
		} else {
			r.settings.TelemetrySettings.Logger.Error("unhandled metric kind")
		}

		switch t := ma.Value.(type) {
		case bool:
			if t {
				pt.SetIntValue(1)
			} else {
				pt.SetIntValue(0)
			}
		case uint16:
			pt.SetIntValue(int64(t))
		case uint32:
			pt.SetIntValue(int64(t))
		case float32:
			pt.SetDoubleValue(float64(t))
		default:
			r.settings.TelemetrySettings.Logger.Error("unhandled metric type", zap.String("type", fmt.Sprintf("%T", ma.Value)))
		}
	}

	if err := r.nextConsumer.ConsumeMetrics(context.Background(), md); err != nil {
		r.settings.TelemetrySettings.Logger.Error("write metrics", zap.Error(err))
	}
}

func (r *modbusReceiver) startFor(name string, observed pcommon.Timestamp) pcommon.Timestamp {
	r.lock.Lock()
	defer r.lock.Unlock()

	st, ok := r.start[name]
	if !ok {
		r.start[name] = observed
		return observed
	}
	return st
}

// Shutdown stops.
func (r *modbusReceiver) Shutdown(ctx context.Context) error {
	if r.cancel == nil {
		return fmt.Errorf("not started")
	}
	r.cancel()
	r.wg.Wait()
	return nil
}
