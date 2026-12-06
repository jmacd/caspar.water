// Copyright The OpenTelemetry Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//       http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package fileexporter

import (
	"context"
	"errors"
	"io"
	"sync"
	"syscall"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
)

var metricsMarshaler = pmetric.JSONMarshaler{}
var logsMarshaler = plog.JSONMarshaler{}

// fileExporter is the implementation of file exporter that writes telemetry data to a file
// in Protobuf-JSON format.
type fileExporter struct {
	mutex  sync.Mutex
	writer io.WriteCloser
	logger *zap.Logger
}

func (e *fileExporter) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (e *fileExporter) ConsumeMetrics(_ context.Context, md pmetric.Metrics) error {
	buf, err := metricsMarshaler.MarshalMetrics(md)
	if err != nil {
		return err
	}
	return exportMessageAsLine(e, buf)
}

func (e *fileExporter) ConsumeLogs(_ context.Context, ld plog.Logs) error {
	buf, err := logsMarshaler.MarshalLogs(ld)
	if err != nil {
		return err
	}
	return exportMessageAsLine(e, buf)
}

func exportMessageAsLine(e *fileExporter, buf []byte) error {
	line := append(buf, '\n')
	e.mutex.Lock()
	defer e.mutex.Unlock()
	for attempt := 0; ; attempt++ {
		n, err := e.writer.Write(line)
		if !errors.Is(err, syscall.ESTALE) {
			if err == nil && n != len(line) {
				return io.ErrShortWrite
			}
			return err
		}

		// Lumberjack drops the cached handle on Close, even if Close reports
		// ESTALE too. Its next Write looks up the archive by name again.
		closeErr := e.writer.Close()
		e.logger.Warn("Discarding stale archive handle", zap.Error(err), zap.NamedError("close_error", closeErr), zap.Int("bytes_written", n))
		if closeErr != nil && !errors.Is(closeErr, syscall.ESTALE) {
			return errors.Join(err, closeErr)
		}
		if n != 0 || attempt != 0 {
			return err
		}
	}
}

func (e *fileExporter) Start(context.Context, component.Host) error {
	return nil
}

// Shutdown stops the exporter and is invoked during shutdown.
func (e *fileExporter) Shutdown(context.Context) error {
	e.mutex.Lock()
	defer e.mutex.Unlock()
	return e.writer.Close()
}
