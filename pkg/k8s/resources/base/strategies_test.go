/*
Copyright 2024.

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

package base

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
	"github.com/kubecloudscaler/kubecloudscaler/pkg/k8s/utils"
	periodPkg "github.com/kubecloudscaler/kubecloudscaler/pkg/period"
)

// mockResourceItem implements ResourceItem for testing.
// Used by both strategies_test.go and processor_test.go.
type mockResourceItem struct {
	name        string
	namespace   string
	annotations map[string]string
}

func (m *mockResourceItem) GetName() string                    { return m.name }
func (m *mockResourceItem) GetNamespace() string               { return m.namespace }
func (m *mockResourceItem) GetAnnotations() map[string]string  { return m.annotations }
func (m *mockResourceItem) SetAnnotations(a map[string]string) { m.annotations = a }

func testLogger() *zerolog.Logger {
	l := zerolog.Nop()
	return &l
}

func newTestPeriod() *periodPkg.Period {
	return &periodPkg.Period{
		Type:        common.PeriodTypeDown,
		StartTime:   time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		EndTime:     time.Date(2024, 1, 1, 8, 0, 0, 0, time.UTC),
		Spec:        &common.RecurringPeriod{Timezone: ptr.To("UTC")},
		MinReplicas: 0,
		MaxReplicas: 5,
	}
}

// ---------------------------------------------------------------------------
// IntReplicasStrategy
// ---------------------------------------------------------------------------

func TestIntReplicasStrategy_ApplyScaling(t *testing.T) {
	annotationMgr := utils.NewAnnotationManager()

	tests := []struct {
		name            string
		periodType      string
		period          *periodPkg.Period
		initReplicas    int32
		initAnnotations map[string]string
		wantReplicas    int32
		wantRestored    bool
		wantErr         bool
		wantAnnotation  bool // expect kubecloudscaler annotations present after call
	}{
		{
			name:           "down: saves original and sets minReplicas",
			periodType:     "down",
			period:         newTestPeriod(),
			initReplicas:   3,
			wantReplicas:   0, // period.MinReplicas
			wantRestored:   false,
			wantAnnotation: true,
		},
		{
			name:           "up: saves original and sets maxReplicas",
			periodType:     "up",
			period:         newTestPeriod(),
			initReplicas:   3,
			wantReplicas:   5, // period.MaxReplicas
			wantRestored:   false,
			wantAnnotation: true,
		},
		{
			name:       "restore: reads saved value from annotations and removes annotations",
			periodType: "restore",
			period:     nil,
			initAnnotations: map[string]string{
				"kubecloudscaler.cloud/original-value":    "3",
				"kubecloudscaler.cloud/period-type":       "down",
				"kubecloudscaler.cloud/period-start-time": "2024-01-01T00:00:00Z",
				"kubecloudscaler.cloud/period-end-time":   "2024-01-01T08:00:00Z",
			},
			initReplicas: 0,
			wantReplicas: 3,
			wantRestored: false,
		},
		{
			name:            "restore: already restored (no annotations) returns true",
			periodType:      "restore",
			period:          nil,
			initAnnotations: map[string]string{},
			initReplicas:    3,
			wantReplicas:    3, // unchanged
			wantRestored:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			replicas := ptr.To(tt.initReplicas)
			annotations := make(map[string]string)
			for k, v := range tt.initAnnotations {
				annotations[k] = v
			}

			resource := &mockResourceItem{
				name:        "test-deploy",
				namespace:   "default",
				annotations: annotations,
			}

			strategy := NewIntReplicasStrategy(
				"Deployment",
				func(_ ResourceItem) *int32 { return replicas },
				func(_ ResourceItem, v *int32) { replicas = v },
				testLogger(),
				annotationMgr,
			)

			assert.Equal(t, "Deployment", strategy.GetKind())

			restored, err := strategy.ApplyScaling(context.Background(), resource, tt.periodType, tt.period)
			if tt.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantRestored, restored)
			assert.Equal(t, tt.wantReplicas, *replicas)

			if tt.wantAnnotation {
				assert.Contains(t, resource.GetAnnotations(), "kubecloudscaler.cloud/original-value")
				assert.Contains(t, resource.GetAnnotations(), "kubecloudscaler.cloud/period-type")
			}
		})
	}
}

// ---------------------------------------------------------------------------
// MinMaxReplicasStrategy
// ---------------------------------------------------------------------------

func TestMinMaxReplicasStrategy_ApplyScaling(t *testing.T) {
	annotationMgr := utils.NewAnnotationManager()

	tests := []struct {
		name            string
		periodType      string
		period          *periodPkg.Period
		initMin         int32
		initMax         int32
		initAnnotations map[string]string
		wantMin         int32
		wantMax         int32
		wantRestored    bool
		wantErr         bool
		wantAnnotation  bool
	}{
		{
			name:           "down: saves original min/max and sets period values",
			periodType:     "down",
			period:         newTestPeriod(),
			initMin:        2,
			initMax:        10,
			wantMin:        0, // period.MinReplicas
			wantMax:        5, // period.MaxReplicas
			wantRestored:   false,
			wantAnnotation: true,
		},
		{
			name:           "up: saves original min/max and sets period values",
			periodType:     "up",
			period:         newTestPeriod(),
			initMin:        2,
			initMax:        10,
			wantMin:        0,
			wantMax:        5,
			wantRestored:   false,
			wantAnnotation: true,
		},
		{
			name:       "restore: reads saved values and removes annotations",
			periodType: "restore",
			period:     nil,
			initAnnotations: map[string]string{
				"kubecloudscaler.cloud/min-original-value": "2",
				"kubecloudscaler.cloud/max-original-value": "10",
				"kubecloudscaler.cloud/period-type":        "down",
				"kubecloudscaler.cloud/period-start-time":  "2024-01-01T00:00:00Z",
				"kubecloudscaler.cloud/period-end-time":    "2024-01-01T08:00:00Z",
			},
			initMin:      0,
			initMax:      5,
			wantMin:      2,
			wantMax:      10,
			wantRestored: false,
		},
		{
			name:            "restore: already restored returns true",
			periodType:      "restore",
			period:          nil,
			initAnnotations: map[string]string{},
			initMin:         2,
			initMax:         10,
			wantMin:         2,  // unchanged
			wantMax:         10, // unchanged
			wantRestored:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			minReplicas := ptr.To(tt.initMin)
			maxReplicas := ptr.To(tt.initMax)
			annotations := make(map[string]string)
			for k, v := range tt.initAnnotations {
				annotations[k] = v
			}

			resource := &mockResourceItem{
				name:        "test-hpa",
				namespace:   "default",
				annotations: annotations,
			}

			strategy := NewMinMaxReplicasStrategy(
				"HPA",
				func(_ ResourceItem) (*int32, *int32) { return minReplicas, maxReplicas },
				func(_ ResourceItem, min, max *int32) { minReplicas = min; maxReplicas = max },
				testLogger(),
				annotationMgr,
			)

			assert.Equal(t, "HPA", strategy.GetKind())

			restored, err := strategy.ApplyScaling(context.Background(), resource, tt.periodType, tt.period)
			if tt.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantRestored, restored)
			assert.Equal(t, tt.wantMin, *minReplicas)
			assert.Equal(t, tt.wantMax, *maxReplicas)

			if tt.wantAnnotation {
				assert.Contains(t, resource.GetAnnotations(), "kubecloudscaler.cloud/min-original-value")
				assert.Contains(t, resource.GetAnnotations(), "kubecloudscaler.cloud/max-original-value")
			}
		})
	}
}

// ---------------------------------------------------------------------------
// BoolSuspendStrategy
// ---------------------------------------------------------------------------

func TestBoolSuspendStrategy_ApplyScaling(t *testing.T) {
	annotationMgr := utils.NewAnnotationManager()

	tests := []struct {
		name            string
		periodType      string
		period          *periodPkg.Period
		initSuspend     bool
		suspended       bool // strategy's suspended field
		onUpError       func(ResourceItem) error
		initAnnotations map[string]string
		wantSuspend     bool
		wantRestored    bool
		wantErr         bool
		wantAnnotation  bool
	}{
		{
			name:           "down: saves original and sets suspended",
			periodType:     "down",
			period:         newTestPeriod(),
			initSuspend:    false,
			suspended:      true,
			wantSuspend:    true,
			wantRestored:   false,
			wantAnnotation: true,
		},
		{
			name:           "up: saves original and sets !suspended",
			periodType:     "up",
			period:         newTestPeriod(),
			initSuspend:    true,
			suspended:      true,
			wantSuspend:    false, // !suspended
			wantRestored:   false,
			wantAnnotation: true,
		},
		{
			name:       "up: onUpError returns error",
			periodType: "up",
			period:     newTestPeriod(),
			suspended:  true,
			onUpError: func(r ResourceItem) error {
				return fmt.Errorf("scale up not supported for %s", r.GetName())
			},
			initSuspend: false,
			wantSuspend: false, // unchanged
			wantErr:     true,
		},
		{
			name:       "restore: reads saved value and removes annotations",
			periodType: "restore",
			period:     nil,
			suspended:  true,
			initAnnotations: map[string]string{
				"kubecloudscaler.cloud/original-value":    "false",
				"kubecloudscaler.cloud/period-type":       "down",
				"kubecloudscaler.cloud/period-start-time": "2024-01-01T00:00:00Z",
				"kubecloudscaler.cloud/period-end-time":   "2024-01-01T08:00:00Z",
			},
			initSuspend:  true,
			wantSuspend:  false,
			wantRestored: false,
		},
		{
			name:            "restore: already restored returns true",
			periodType:      "restore",
			period:          nil,
			suspended:       true,
			initAnnotations: map[string]string{},
			initSuspend:     false,
			wantSuspend:     false, // unchanged
			wantRestored:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			suspend := ptr.To(tt.initSuspend)
			annotations := make(map[string]string)
			for k, v := range tt.initAnnotations {
				annotations[k] = v
			}

			resource := &mockResourceItem{
				name:        "test-cronjob",
				namespace:   "default",
				annotations: annotations,
			}

			strategy := NewBoolSuspendStrategy(
				"CronJob",
				func(_ ResourceItem) *bool { return suspend },
				func(_ ResourceItem, v *bool) { suspend = v },
				tt.suspended,
				testLogger(),
				tt.onUpError,
				annotationMgr,
			)

			assert.Equal(t, "CronJob", strategy.GetKind())

			restored, err := strategy.ApplyScaling(context.Background(), resource, tt.periodType, tt.period)
			if tt.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantRestored, restored)
			assert.Equal(t, tt.wantSuspend, *suspend)

			if tt.wantAnnotation {
				assert.Contains(t, resource.GetAnnotations(), "kubecloudscaler.cloud/original-value")
				assert.Contains(t, resource.GetAnnotations(), "kubecloudscaler.cloud/period-type")
			}
		})
	}
}

// ---------------------------------------------------------------------------
// CNPGHibernateStrategy
// ---------------------------------------------------------------------------

func TestCNPGHibernateStrategy_ApplyScaling(t *testing.T) {
	annotationMgr := utils.NewAnnotationManager()

	tests := []struct {
		name            string
		periodType      string
		period          *periodPkg.Period
		initAnnotations map[string]string
		wantHibernation string // "" means the annotation must be absent
		wantRestored    bool
	}{
		{
			name:            "down: hibernates and records original state",
			periodType:      "down",
			period:          newTestPeriod(),
			wantHibernation: CNPGHibernationOn,
		},
		{
			name:            "up: resumes and records original state",
			periodType:      "up",
			period:          newTestPeriod(),
			initAnnotations: map[string]string{CNPGHibernationAnnotation: CNPGHibernationOn},
			wantHibernation: CNPGHibernationOff,
		},
		{
			name:       "restore: was hibernated, returns to hibernated",
			periodType: "restore",
			period:     nil,
			initAnnotations: map[string]string{
				CNPGHibernationAnnotation:              CNPGHibernationOff,
				"kubecloudscaler.cloud/original-value": "true",
			},
			wantHibernation: CNPGHibernationOn,
		},
		{
			name:       "restore: was not hibernated, removes annotation",
			periodType: "restore",
			period:     nil,
			initAnnotations: map[string]string{
				CNPGHibernationAnnotation:              CNPGHibernationOn,
				"kubecloudscaler.cloud/original-value": "false",
			},
			wantHibernation: "",
		},
		{
			name:            "restore: already restored is a no-op",
			periodType:      "restore",
			period:          nil,
			initAnnotations: map[string]string{},
			wantHibernation: "",
			wantRestored:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			annotations := make(map[string]string)
			for k, v := range tt.initAnnotations {
				annotations[k] = v
			}

			resource := &mockResourceItem{name: "test-cluster", namespace: "default", annotations: annotations}
			strategy := NewCNPGHibernateStrategy("cnpgcluster", testLogger(), annotationMgr)

			assert.Equal(t, "cnpgcluster", strategy.GetKind())

			restored, err := strategy.ApplyScaling(context.Background(), resource, tt.periodType, tt.period)
			require.NoError(t, err)
			assert.Equal(t, tt.wantRestored, restored)

			if tt.wantHibernation == "" {
				assert.NotContains(t, resource.GetAnnotations(), CNPGHibernationAnnotation)
			} else {
				assert.Equal(t, tt.wantHibernation, resource.GetAnnotations()[CNPGHibernationAnnotation])
			}
		})
	}
}

// TestCNPGHibernateStrategy_Lifecycle drives a single resource through a
// down -> up -> restore sequence to verify the original state captured on the
// first action survives later transitions and is honored on restore.
func TestCNPGHibernateStrategy_Lifecycle(t *testing.T) {
	annotationMgr := utils.NewAnnotationManager()
	strategy := NewCNPGHibernateStrategy("cnpgcluster", testLogger(), annotationMgr)
	ctx := context.Background()

	t.Run("originally not hibernated", func(t *testing.T) {
		resource := &mockResourceItem{name: "c", namespace: "default", annotations: map[string]string{}}

		_, err := strategy.ApplyScaling(ctx, resource, "down", newTestPeriod())
		require.NoError(t, err)
		assert.Equal(t, CNPGHibernationOn, resource.GetAnnotations()[CNPGHibernationAnnotation])

		_, err = strategy.ApplyScaling(ctx, resource, "up", newTestPeriod())
		require.NoError(t, err)
		assert.Equal(t, CNPGHibernationOff, resource.GetAnnotations()[CNPGHibernationAnnotation])

		_, err = strategy.ApplyScaling(ctx, resource, "restore", nil)
		require.NoError(t, err)
		assert.NotContains(t, resource.GetAnnotations(), CNPGHibernationAnnotation)
		assert.NotContains(t, resource.GetAnnotations(), "kubecloudscaler.cloud/original-value")
	})

	t.Run("originally hibernated", func(t *testing.T) {
		resource := &mockResourceItem{
			name:        "c",
			namespace:   "default",
			annotations: map[string]string{CNPGHibernationAnnotation: CNPGHibernationOn},
		}

		_, err := strategy.ApplyScaling(ctx, resource, "up", newTestPeriod())
		require.NoError(t, err)
		assert.Equal(t, CNPGHibernationOff, resource.GetAnnotations()[CNPGHibernationAnnotation])

		_, err = strategy.ApplyScaling(ctx, resource, "restore", nil)
		require.NoError(t, err)
		assert.Equal(t, CNPGHibernationOn, resource.GetAnnotations()[CNPGHibernationAnnotation])
		assert.NotContains(t, resource.GetAnnotations(), "kubecloudscaler.cloud/original-value")
	})
}

type mockStopItem struct {
	mockResourceItem
	stop    any
	hasStop bool
}

func (m *mockStopItem) Stop() (any, bool) { return m.stop, m.hasStop }
func (m *mockStopItem) SetStop(v any)     { m.stop = v; m.hasStop = true }
func (m *mockStopItem) RemoveStop()       { m.stop = nil; m.hasStop = false }

var _ StopFieldItem = (*mockStopItem)(nil)

const (
	stopOrigKey   = "kubecloudscaler.cloud/original-value"
	stopScalerPfx = "kubecloudscaler.cloud/"
	stopForeignK  = "team"
	stopForeignV  = "data"
)

func stopPeriod(periodType common.PeriodType, shift time.Duration) *periodPkg.Period {
	return &periodPkg.Period{
		Type:      periodType,
		StartTime: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).Add(shift),
		EndTime:   time.Date(2024, 1, 1, 8, 0, 0, 0, time.UTC).Add(shift),
		Spec:      &common.RecurringPeriod{Timezone: ptr.To("UTC")},
	}
}

func noactionStopPeriod() *periodPkg.Period {
	return stopPeriod(common.PeriodType(periodPkg.NoactionPeriodName), 0)
}

func heldStopAnnotations(orig string, p *periodPkg.Period) map[string]string {
	annotations := map[string]string{stopForeignK: stopForeignV, stopOrigKey: orig}
	return utils.NewAnnotationManager().AddAnnotations(annotations, p)
}

func newStopItem(annotations map[string]string, stop any, hasStop bool) *mockStopItem {
	if annotations == nil {
		annotations = map[string]string{stopForeignK: stopForeignV}
	}
	return &mockStopItem{
		mockResourceItem: mockResourceItem{name: "chi", namespace: "default", annotations: annotations},
		stop:             stop,
		hasStop:          hasStop,
	}
}

func scalerKeys(annotations map[string]string) []string {
	var keys []string
	for k := range annotations {
		if strings.HasPrefix(k, stopScalerPfx) {
			keys = append(keys, k)
		}
	}
	return keys
}

func newTestAltinityStopStrategy() *AltinityStopStrategy {
	return NewAltinityStopStrategy("clickhouseinstallation", testLogger(), utils.NewAnnotationManager())
}

func TestAltinityStopStrategy_GetKind(t *testing.T) {
	var strategy ScalingStrategy = NewAltinityStopStrategy("clickhousekeeperinstallation", testLogger(), utils.NewAnnotationManager())
	assert.Equal(t, "clickhousekeeperinstallation", strategy.GetKind())
}

func TestAltinityStopStrategy_ApplyScaling(t *testing.T) {
	periodP := stopPeriod(common.PeriodTypeDown, 0)
	actedDown := func(orig string) map[string]string {
		return utils.NewAnnotationManager().AddAnnotations(
			map[string]string{stopForeignK: stopForeignV, stopOrigKey: orig}, periodP)
	}
	actedUp := func(orig string) map[string]string {
		return utils.NewAnnotationManager().AddAnnotations(
			map[string]string{stopForeignK: stopForeignV, stopOrigKey: orig}, stopPeriod(common.PeriodTypeUp, 0))
	}
	restored := map[string]string{stopForeignK: stopForeignV}

	tests := []struct {
		name            string
		initAnnotations map[string]string
		initStop        any
		initHasStop     bool
		periodType      string
		period          *periodPkg.Period
		wantRestored    bool
		wantErr         string
		wantUnchanged   bool
		wantStop        any
		wantHasStop     bool
		wantAnnotations map[string]string
	}{
		{
			name:            "AC1 no stop, down: acts with orig null",
			periodType:      "down",
			period:          periodP,
			wantStop:        "1",
			wantHasStop:     true,
			wantAnnotations: actedDown("null"),
		},
		{
			name:            "AC2 stop off, down: acts with orig quoted string",
			initStop:        "off",
			initHasStop:     true,
			periodType:      "down",
			period:          periodP,
			wantStop:        "1",
			wantHasStop:     true,
			wantAnnotations: actedDown(`"off"`),
		},
		{
			name:            "AC3a held, down same period: holds",
			initAnnotations: heldStopAnnotations("null", periodP),
			initStop:        "1",
			initHasStop:     true,
			periodType:      "down",
			period:          periodP,
			wantRestored:    true,
			wantUnchanged:   true,
		},
		{
			name:            "AC3b held, down period 24h later: holds and keeps the first period annotations",
			initAnnotations: heldStopAnnotations("null", periodP),
			initStop:        "1",
			initHasStop:     true,
			periodType:      "down",
			period:          stopPeriod(common.PeriodTypeDown, 24*time.Hour),
			wantRestored:    true,
			wantUnchanged:   true,
		},
		{
			name:          "AC4 stop Yes without orig, down: already stopped",
			initStop:      "Yes",
			initHasStop:   true,
			periodType:    "down",
			period:        periodP,
			wantRestored:  true,
			wantUnchanged: true,
		},
		{
			name:          "AC5 no stop, up: already running",
			periodType:    "up",
			period:        stopPeriod(common.PeriodTypeUp, 0),
			wantRestored:  true,
			wantUnchanged: true,
		},
		{
			name:            "AC6 stop true, up: acts with orig true",
			initStop:        true,
			initHasStop:     true,
			periodType:      "up",
			period:          stopPeriod(common.PeriodTypeUp, 0),
			wantStop:        "0",
			wantHasStop:     true,
			wantAnnotations: actedUp("true"),
		},
		{
			name:            "AC7 orig null and stop 1, up: restores",
			initAnnotations: heldStopAnnotations("null", periodP),
			initStop:        "1",
			initHasStop:     true,
			periodType:      "up",
			period:          stopPeriod(common.PeriodTypeUp, 0),
			wantHasStop:     false,
			wantAnnotations: restored,
		},
		{
			name:            "AC8 orig null and stop 1, out of period: removes stop and scaler annotations",
			initAnnotations: heldStopAnnotations("null", periodP),
			initStop:        "1",
			initHasStop:     true,
			periodType:      periodPkg.NoactionPeriodName,
			period:          noactionStopPeriod(),
			wantHasStop:     false,
			wantAnnotations: restored,
		},
		{
			name:            "AC9 orig no and stop 1, out of period: restores the string",
			initAnnotations: heldStopAnnotations(`"no"`, periodP),
			initStop:        "1",
			initHasStop:     true,
			periodType:      periodPkg.NoactionPeriodName,
			period:          noactionStopPeriod(),
			wantStop:        "no",
			wantHasStop:     true,
			wantAnnotations: restored,
		},
		{
			name:            "AC10 orig true and stop 0, out of period: restores the bool",
			initAnnotations: heldStopAnnotations("true", stopPeriod(common.PeriodTypeUp, 0)),
			initStop:        "0",
			initHasStop:     true,
			periodType:      periodPkg.NoactionPeriodName,
			period:          noactionStopPeriod(),
			wantStop:        true,
			wantHasStop:     true,
			wantAnnotations: restored,
		},
		{
			name:          "AC11 no orig and stop 1, out of period: nothing",
			initStop:      "1",
			initHasStop:   true,
			periodType:    periodPkg.NoactionPeriodName,
			period:        noactionStopPeriod(),
			wantRestored:  true,
			wantUnchanged: true,
		},
		{
			name:            "AC12 orig abc, out of period: error and no change",
			initAnnotations: heldStopAnnotations("abc", periodP),
			initStop:        "1",
			initHasStop:     true,
			periodType:      periodPkg.NoactionPeriodName,
			period:          noactionStopPeriod(),
			wantErr:         "original-value",
			wantUnchanged:   true,
		},
		{
			name:            "AC12 orig abc, down: error and no change",
			initAnnotations: heldStopAnnotations("abc", periodP),
			initStop:        "1",
			initHasStop:     true,
			periodType:      "down",
			period:          stopPeriod(common.PeriodTypeDown, 24*time.Hour),
			wantErr:         "original-value",
			wantUnchanged:   true,
		},
		{
			name:            "AC12 orig abc, up: error and no change",
			initAnnotations: heldStopAnnotations("abc", periodP),
			initStop:        "1",
			initHasStop:     true,
			periodType:      "up",
			period:          stopPeriod(common.PeriodTypeUp, 0),
			wantErr:         "original-value",
			wantUnchanged:   true,
		},
		{
			name:            "Bookkeeping orig present, live stop changed, down: acts and keeps orig",
			initAnnotations: heldStopAnnotations("null", stopPeriod(common.PeriodTypeDown, -24*time.Hour)),
			initStop:        "no",
			initHasStop:     true,
			periodType:      "down",
			period:          periodP,
			wantStop:        "1",
			wantHasStop:     true,
			wantAnnotations: actedDown("null"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			item := newStopItem(tt.initAnnotations, tt.initStop, tt.initHasStop)
			beforeAnnotations := maps.Clone(item.GetAnnotations())

			gotRestored, err := newTestAltinityStopStrategy().ApplyScaling(context.Background(), item, tt.periodType, tt.period)

			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.wantRestored, gotRestored)
			}

			gotStop, gotHasStop := item.Stop()
			if tt.wantUnchanged {
				assert.Equal(t, beforeAnnotations, item.GetAnnotations())
				assert.Equal(t, tt.initHasStop, gotHasStop)
				assert.Equal(t, tt.initStop, gotStop)
				return
			}

			assert.Equal(t, tt.wantAnnotations, item.GetAnnotations())
			assert.Equal(t, tt.wantHasStop, gotHasStop)
			if tt.wantHasStop {
				assert.Equal(t, tt.wantStop, gotStop)
			}
		})
	}
}

func TestAltinityStopStrategy_AC13_Shapes(t *testing.T) {
	tests := []struct {
		name         string
		initStop     any
		initHasStop  bool
		actType      common.PeriodType
		wantActStop  string
		wantOrig     string
		wantRestored any
		wantPresent  bool
	}{
		{name: "S1 absent", actType: common.PeriodTypeDown, wantActStop: "1", wantOrig: "null"},
		{name: "S2 null", initStop: nil, initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1", wantOrig: "null"},
		{
			name: "S3 1", initStop: "1", initHasStop: true, actType: common.PeriodTypeUp, wantActStop: "0",
			wantOrig: `"1"`, wantRestored: "1", wantPresent: true,
		},
		{
			name: "S3 TRUE", initStop: "TRUE", initHasStop: true, actType: common.PeriodTypeUp, wantActStop: "0",
			wantOrig: `"TRUE"`, wantRestored: "TRUE", wantPresent: true,
		},
		{
			name: "S3 Yes", initStop: "Yes", initHasStop: true, actType: common.PeriodTypeUp, wantActStop: "0",
			wantOrig: `"Yes"`, wantRestored: "Yes", wantPresent: true,
		},
		{
			name: "S3 On", initStop: "On", initHasStop: true, actType: common.PeriodTypeUp, wantActStop: "0",
			wantOrig: `"On"`, wantRestored: "On", wantPresent: true,
		},
		{
			name: "S3 ENABLE", initStop: "ENABLE", initHasStop: true, actType: common.PeriodTypeUp, wantActStop: "0",
			wantOrig: `"ENABLE"`, wantRestored: "ENABLE", wantPresent: true,
		},
		{
			name: "S3 Enabled", initStop: "Enabled", initHasStop: true, actType: common.PeriodTypeUp, wantActStop: "0",
			wantOrig: `"Enabled"`, wantRestored: "Enabled", wantPresent: true,
		},
		{
			name: "S4 0", initStop: "0", initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: `"0"`, wantRestored: "0", wantPresent: true,
		},
		{
			name: "S4 False", initStop: "False", initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: `"False"`, wantRestored: "False", wantPresent: true,
		},
		{
			name: "S4 no", initStop: "no", initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: `"no"`, wantRestored: "no", wantPresent: true,
		},
		{
			name: "S4 OFF", initStop: "OFF", initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: `"OFF"`, wantRestored: "OFF", wantPresent: true,
		},
		{
			name: "S4 Disable", initStop: "Disable", initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: `"Disable"`, wantRestored: "Disable", wantPresent: true,
		},
		{
			name: "S4 disabled", initStop: "disabled", initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: `"disabled"`, wantRestored: "disabled", wantPresent: true,
		},
		{
			name: "S5 maybe", initStop: "maybe", initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: `"maybe"`, wantRestored: "maybe", wantPresent: true,
		},
		{
			name: "S5 empty string", initStop: "", initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: `""`, wantRestored: "", wantPresent: true,
		},
		{
			name: "S6 true", initStop: true, initHasStop: true, actType: common.PeriodTypeUp, wantActStop: "0",
			wantOrig: "true", wantRestored: true, wantPresent: true,
		},
		{
			name: "S6 false", initStop: false, initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: "false", wantRestored: false, wantPresent: true,
		},
		{
			name: "S7 int64 1", initStop: int64(1), initHasStop: true, actType: common.PeriodTypeUp, wantActStop: "0",
			wantOrig: "1", wantRestored: int64(1), wantPresent: true,
		},
		{
			name: "S7 int64 0", initStop: int64(0), initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: "0", wantRestored: int64(0), wantPresent: true,
		},
		{
			name: "S7 int64 -1", initStop: int64(-1), initHasStop: true, actType: common.PeriodTypeUp, wantActStop: "0",
			wantOrig: "-1", wantRestored: int64(-1), wantPresent: true,
		},
		{
			name: "S8 float 1.5", initStop: 1.5, initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: "1.5", wantRestored: 1.5, wantPresent: true,
		},
		{
			name: "S8 empty object", initStop: map[string]any{}, initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: "{}", wantRestored: map[string]any{}, wantPresent: true,
		},
		{
			name: "S8 empty array", initStop: []any{}, initHasStop: true, actType: common.PeriodTypeDown, wantActStop: "1",
			wantOrig: "[]", wantRestored: []any{}, wantPresent: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			strategy := newTestAltinityStopStrategy()
			item := newStopItem(nil, tt.initStop, tt.initHasStop)
			actPeriod := stopPeriod(tt.actType, 0)

			gotRestored, err := strategy.ApplyScaling(ctx, item, string(tt.actType), actPeriod)
			require.NoError(t, err)
			assert.False(t, gotRestored)
			gotStop, gotHasStop := item.Stop()
			assert.True(t, gotHasStop)
			assert.Equal(t, tt.wantActStop, gotStop)
			assert.Equal(t, tt.wantOrig, item.GetAnnotations()[stopOrigKey])
			assert.Equal(t, string(tt.actType), item.GetAnnotations()["kubecloudscaler.cloud/period-type"])

			gotRestored, err = strategy.ApplyScaling(ctx, item, periodPkg.NoactionPeriodName, noactionStopPeriod())
			require.NoError(t, err)
			assert.False(t, gotRestored)
			gotStop, gotHasStop = item.Stop()
			assert.Equal(t, tt.wantPresent, gotHasStop)
			if tt.wantPresent {
				assert.IsType(t, tt.wantRestored, gotStop)
				assert.Equal(t, tt.wantRestored, gotStop)
			}
			assert.Empty(t, scalerKeys(item.GetAnnotations()))
			assert.Equal(t, stopForeignV, item.GetAnnotations()[stopForeignK])
		})
	}
}

func TestAltinityStopStrategy_Lifecycle(t *testing.T) {
	ctx := context.Background()

	t.Run("AC3 down then down 24h later holds without touching the item", func(t *testing.T) {
		strategy := newTestAltinityStopStrategy()
		item := newStopItem(nil, nil, false)
		first := stopPeriod(common.PeriodTypeDown, 0)

		gotRestored, err := strategy.ApplyScaling(ctx, item, "down", first)
		require.NoError(t, err)
		require.False(t, gotRestored)
		afterFirst := maps.Clone(item.GetAnnotations())

		gotRestored, err = strategy.ApplyScaling(ctx, item, "down", stopPeriod(common.PeriodTypeDown, 24*time.Hour))
		require.NoError(t, err)
		assert.True(t, gotRestored)
		assert.Equal(t, afterFirst, item.GetAnnotations())
		gotStop, gotHasStop := item.Stop()
		assert.True(t, gotHasStop)
		assert.Equal(t, "1", gotStop)
	})

	t.Run("AC7 down then up on a running item restores it", func(t *testing.T) {
		strategy := newTestAltinityStopStrategy()
		item := newStopItem(nil, nil, false)

		_, err := strategy.ApplyScaling(ctx, item, "down", stopPeriod(common.PeriodTypeDown, 0))
		require.NoError(t, err)

		gotRestored, err := strategy.ApplyScaling(ctx, item, "up", stopPeriod(common.PeriodTypeUp, 8*time.Hour))
		require.NoError(t, err)
		assert.False(t, gotRestored)
		_, gotHasStop := item.Stop()
		assert.False(t, gotHasStop)
		assert.Equal(t, map[string]string{stopForeignK: stopForeignV}, item.GetAnnotations())
	})

	t.Run("AC22 S1 down then forced restore ends as AC8", func(t *testing.T) {
		strategy := newTestAltinityStopStrategy()
		item := newStopItem(nil, nil, false)

		_, err := strategy.ApplyScaling(ctx, item, "down", stopPeriod(common.PeriodTypeDown, 0))
		require.NoError(t, err)

		gotRestored, err := strategy.ApplyScaling(ctx, item, periodPkg.NoactionPeriodName, noactionStopPeriod())
		require.NoError(t, err)
		assert.False(t, gotRestored)
		_, gotHasStop := item.Stop()
		assert.False(t, gotHasStop)
		assert.Equal(t, map[string]string{stopForeignK: stopForeignV}, item.GetAnnotations())
	})
}

type requiredMaxResource struct{ *mockResourceItem }

func (requiredMaxResource) RequiresMaxReplicas() bool { return true }

func TestMinMaxStrategyReturnsErrorForMissingRequiredMax(t *testing.T) {
	am := utils.NewAnnotationManager()
	optional := am.(utils.OptionalBoundsAnnotationManager)
	annotations := optional.AddMinMaxBounds(nil, newTestPeriod(), ptr.To(int32(1)), nil)
	resource := &requiredMaxResource{&mockResourceItem{
		name: "hpa", namespace: "default", annotations: annotations,
	}}
	strategy := NewMinMaxReplicasStrategy(
		"hpa",
		func(ResourceItem) (*int32, *int32) { return ptr.To(int32(0)), ptr.To(int32(5)) },
		func(ResourceItem, *int32, *int32) {},
		testLogger(),
		am,
	)

	restored, err := strategy.ApplyScaling(context.Background(), resource, "restore", nil)
	require.Error(t, err)
	assert.False(t, restored)
}

func TestMinMaxStrategyRequiredMaxErrorPreservesRetryState(t *testing.T) {
	am := utils.NewAnnotationManager()
	optional := am.(utils.OptionalBoundsAnnotationManager)
	annotations := optional.AddMinMaxBounds(nil, newTestPeriod(), ptr.To(int32(1)), nil)
	original := maps.Clone(annotations)
	resource := &requiredMaxResource{&mockResourceItem{
		name: "hpa", namespace: "default", annotations: annotations,
	}}
	strategy := NewMinMaxReplicasStrategy(
		"hpa",
		func(ResourceItem) (*int32, *int32) { return ptr.To(int32(0)), ptr.To(int32(5)) },
		func(ResourceItem, *int32, *int32) {},
		testLogger(),
		am,
	)

	_, err := strategy.ApplyScaling(context.Background(), resource, "restore", nil)
	require.Error(t, err)
	assert.Equal(t, original, resource.GetAnnotations())
	_, err = strategy.ApplyScaling(context.Background(), resource, "restore", nil)
	require.Error(t, err)
}

func TestMinMaxStrategyErrorGetterRejectsOutOfRange(t *testing.T) {
	expected := errors.New("out of range")
	strategy := NewMinMaxReplicasStrategyWithErrorGetter(
		"ars",
		func(ResourceItem) (*int32, *int32, error) { return nil, nil, expected },
		func(ResourceItem, *int32, *int32) {},
		testLogger(),
		utils.NewAnnotationManager(),
	)

	_, err := strategy.ApplyScaling(context.Background(), &mockResourceItem{}, "down", newTestPeriod())
	require.ErrorIs(t, err, expected)
}

func TestAltinityStopStrategy_NotStopFieldItem(t *testing.T) {
	tests := []struct {
		name       string
		periodType string
		period     *periodPkg.Period
	}{
		{name: "Design down", periodType: "down", period: stopPeriod(common.PeriodTypeDown, 0)},
		{name: "Design up", periodType: "up", period: stopPeriod(common.PeriodTypeUp, 0)},
		{name: "Design noaction", periodType: periodPkg.NoactionPeriodName, period: noactionStopPeriod()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resource := &mockResourceItem{name: "chi", namespace: "default", annotations: map[string]string{}}
			_, err := newTestAltinityStopStrategy().ApplyScaling(context.Background(), resource, tt.periodType, tt.period)
			require.Error(t, err)
			assert.Empty(t, resource.GetAnnotations())
		})
	}
}
