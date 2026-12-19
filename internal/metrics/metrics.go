/*
Copyright 2025.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package metrics provides Prometheus metrics for the kubecloudscaler operator.
package metrics

import (
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	ctrlmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
)

const (
	metricNamespace = "kubecloudscaler"
	labelController = "controller"

	// ControllerK8sScaler is the Prometheus controller label for the K8s scaler.
	ControllerK8sScaler = "k8s_scaler"
	// ControllerGcpScaler is the Prometheus controller label for the GCP scaler.
	ControllerGcpScaler = "gcp_scaler"
	// ControllerFlow is the Prometheus controller label for the Flow controller.
	ControllerFlow = "flow"

	// ResultSuccess is the reconciliation result label for success.
	ResultSuccess = "success"
	// ResultCriticalError is the reconciliation result label for critical errors.
	ResultCriticalError = "critical_error"
	// ResultRecoverableError is the reconciliation result label for recoverable errors.
	ResultRecoverableError = "recoverable_error"
	// ResultUnclassifiedError is the reconciliation result label for unclassified errors.
	ResultUnclassifiedError = "unclassified_error"

	// ScalingSuccess is the scaling operation result label for success.
	ScalingSuccess = "success"
	// ScalingFailed is the scaling operation result label for failure.
	ScalingFailed = "failed"
)

var (
	initOnce sync.Once
	// DefaultRecorder is the global recorder used by controllers when none is injected.
	DefaultRecorder Recorder = &noopRecorder{}
)

// Recorder records operator metrics. Controllers use this interface for testability.
type Recorder interface {
	RecordReconcile(controller, result string, durationSeconds float64)
	RecordScaling(controller, resourceKind, result string, count int)
	RecordPeriodActive(controller, periodType string)
}

// Init registers custom metrics with the controller-runtime metrics registry,
// which is the same registry exposed by the /metrics endpoint.
// Safe to call multiple times; registration runs once.
// Controllers should call Init from main before starting the manager.
func Init() {
	initOnce.Do(registerMetrics)
}

func registerMetrics() {
	ctrlmetrics.Registry.MustRegister(
		reconcileTotal,
		reconcileDurationSeconds,
		scalingOperationsTotal,
		periodActivationsTotal,
	)
	DefaultRecorder = newPromRecorder()
}

var (
	reconcileTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricNamespace,
			Name:      "reconcile_total",
			Help:      "Total number of reconciliations by controller and result (success, critical_error, recoverable_error).",
		},
		[]string{labelController, "result"},
	)

	reconcileDurationSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: metricNamespace,
			Name:      "reconcile_duration_seconds",
			Help:      "Duration of reconciliation in seconds by controller.",
			Buckets:   prometheus.ExponentialBuckets(0.001, 2.5, 12),
		},
		[]string{labelController},
	)

	scalingOperationsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricNamespace,
			Name:      "scaling_operations_total",
			Help:      "Total number of scaling operations by controller, resource kind, and result (success, failed).",
		},
		[]string{labelController, "resource_kind", "result"},
	)

	periodActivationsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricNamespace,
			Name:      "period_activations_total",
			Help:      "Total number of times a period was set as active by controller and period type (up, down, noaction).",
		},
		[]string{labelController, "period_type"},
	)
)

type promRecorder struct{}

func newPromRecorder() *promRecorder {
	return &promRecorder{}
}

func (p *promRecorder) RecordReconcile(controller, result string, durationSeconds float64) {
	reconcileTotal.WithLabelValues(controller, result).Inc()
	reconcileDurationSeconds.WithLabelValues(controller).Observe(durationSeconds)
}

func (p *promRecorder) RecordScaling(controller, resourceKind, result string, count int) {
	if count <= 0 {
		return
	}
	scalingOperationsTotal.WithLabelValues(controller, resourceKind, result).Add(float64(count))
}

func (p *promRecorder) RecordPeriodActive(controller, periodType string) {
	periodActivationsTotal.WithLabelValues(controller, periodType).Inc()
}

// noopRecorder is used when metrics are disabled or in tests.
type noopRecorder struct{}

func (noopRecorder) RecordReconcile(_, _ string, _ float64) {}

func (noopRecorder) RecordScaling(_, _, _ string, _ int) {}

func (noopRecorder) RecordPeriodActive(_, _ string) {}

// GetRecorder returns the default recorder. After Init(), it returns the Prometheus recorder.
func GetRecorder() Recorder {
	return DefaultRecorder
}

// NormalizePeriodType returns a label-safe period type (up, down, noaction). Empty or unknown becomes "noaction".
func NormalizePeriodType(periodType string) string {
	switch periodType {
	case "up", "down", "noaction":
		return periodType
	default:
		return "noaction"
	}
}

// ScalingResult holds Kind for aggregation (avoids metrics depending on api/common).
type ScalingResult struct {
	Kind string
}

// RecordScalingFromResults aggregates success and failed results by kind and records scaling metrics.
func RecordScalingFromResults(rec Recorder, controller string, success, failed []ScalingResult) {
	successByKind := make(map[string]int)
	for _, s := range success {
		successByKind[s.Kind]++
	}
	for kind, n := range successByKind {
		rec.RecordScaling(controller, kind, ScalingSuccess, n)
	}
	failedByKind := make(map[string]int)
	for _, f := range failed {
		failedByKind[f.Kind]++
	}
	for kind, n := range failedByKind {
		rec.RecordScaling(controller, kind, ScalingFailed, n)
	}
}
