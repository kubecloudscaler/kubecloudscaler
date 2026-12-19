// Package common defines shared period and time types for kubecloudscaler APIs.
//
// +kubebuilder:object:generate=true
package common

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// PeriodType represents the type of a scaling period.
// +kubebuilder:validation:Enum=down;up
type PeriodType string

const (
	// PeriodTypeDown scales resources down during the period.
	PeriodTypeDown PeriodType = "down"
	// PeriodTypeUp scales resources up during the period.
	PeriodTypeUp PeriodType = "up"
)

// DayOfWeek represents a day of the week for recurring periods.
type DayOfWeek string

// Weekday and special day selectors for recurring periods (mon–sun, or all).
const (
	DayMonday    DayOfWeek = "mon"
	DayTuesday   DayOfWeek = "tue"
	DayWednesday DayOfWeek = "wed"
	DayThursday  DayOfWeek = "thu"
	DayFriday    DayOfWeek = "fri"
	DaySaturday  DayOfWeek = "sat"
	DaySunday    DayOfWeek = "sun"
	DayAll       DayOfWeek = "all"
)

// ScalerPeriod defines a scaling period with time constraints and replica limits.
type ScalerPeriod struct {
	Type PeriodType `json:"type"`
	Time TimePeriod `json:"time"`
	// Minimum replicas
	MinReplicas *int32 `json:"minReplicas,omitempty"`
	// Maximum replicas
	MaxReplicas *int32 `json:"maxReplicas,omitempty"`

	// Name of the period
	// +kubebuilder:validation:Pattern=`^(|[a-zA-Z0-9][a-zA-Z0-9_-]*)$`
	Name string `json:"name,omitempty"`
}

// TimePeriod defines the time configuration for a scaling period.
type TimePeriod struct {
	Recurring *RecurringPeriod `json:"recurring,omitempty"`
	Fixed     *FixedPeriod     `json:"fixed,omitempty"`
}

// RecurringPeriod defines a recurring time period for scaling operations.
type RecurringPeriod struct {
	Days []DayOfWeek `json:"days"`
	// +kubebuilder:validation:Pattern=`^([0-1]?[0-9]|2[0-3]):[0-5][0-9]$`
	StartTime string `json:"startTime"`
	// +kubebuilder:validation:Pattern=`^([0-1]?[0-9]|2[0-3]):[0-5][0-9]$`
	EndTime  string  `json:"endTime"`
	Timezone *string `json:"timezone,omitempty"`
	// Run once at StartTime
	Once *bool `json:"once,omitempty"`
	// +kubebuilder:validation:Pattern=`^\d*s$`
	// GracePeriod is parsed but not applied by the controller.
	GracePeriod *string `json:"gracePeriod,omitempty"`
	// Reverse the period
	Reverse *bool `json:"reverse,omitempty"`
}

// FixedPeriod defines a fixed time period for scaling operations.
type FixedPeriod struct {
	// +kubebuilder:validation:Pattern=`^\d{4}-(0?[1-9]|1[0,1,2])-(0?[1-9]|[12][0-9]|3[01]) ([0-1]?[0-9]|2[0-3]):[0-5]?[0-9]:[0-5]?[0-9]$`
	StartTime string `json:"startTime"`
	// +kubebuilder:validation:Pattern=`^\d{4}-(0?[1-9]|1[0,1,2])-(0?[1-9]|[12][0-9]|3[01]) ([0-1]?[0-9]|2[0-3]):[0-5]?[0-9]:[0-5]?[0-9]$`
	EndTime  string  `json:"endTime"`
	Timezone *string `json:"timezone,omitempty"`
	// Run once at StartTime
	Once *bool `json:"once,omitempty"`
	// Grace period in seconds for deployments before scaling down.
	// Parsed but not applied by the controller.
	// +kubebuilder:validation:Pattern=`^\d*s$`
	GracePeriod *string `json:"gracePeriod,omitempty"`
	// Reverse the period
	Reverse *bool `json:"reverse,omitempty"`
}

// ScalerStatus defines the observed state of Scaler.
type ScalerStatus struct {
	CurrentPeriod *ScalerStatusPeriod `json:"currentPeriod,omitempty"`

	// comments is a legacy, one-line human-readable summary. conditions[].message is canonical.
	Comments *string `json:"comments,omitempty"`

	// observedGeneration is the spec generation last reconciled.
	// Clients compare it to metadata.generation; a lower value means the status is stale.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// conditions describe the scaler health.
	// The only type is Ready.
	// +listType=map
	// +listMapKey=type
	// +optional
	// +patchMergeKey=type
	// +patchStrategy=merge
	Conditions []metav1.Condition `json:"conditions,omitempty" patchStrategy:"merge" patchMergeKey:"type"`
}

// ScalerStatusPeriod defines the current period status for a scaler.
type ScalerStatusPeriod struct {
	Spec    *TimePeriod `json:"spec"`
	SpecSHA string      `json:"specSHA"`
	Name    string      `json:"name,omitempty"`
	Type    string      `json:"type"`

	// lastTransitionTime is when type or name last changed.
	// It is domain state ("down since"), distinct from the Ready condition's lastTransitionTime,
	// which also moves when a failure appears or clears.
	// +optional
	LastTransitionTime *metav1.Time `json:"lastTransitionTime,omitempty"`

	// +listType=atomic
	Successful []ScalerStatusSuccess `json:"success,omitempty"`
	// +listType=atomic
	Failed []ScalerStatusFailed `json:"failed,omitempty"`
}

// ScalerStatusSuccess represents a successful scaling operation.
type ScalerStatusSuccess struct {
	Kind string `json:"kind"`
	Name string `json:"name"`

	// namespace of the scaled object. Empty for cluster-scoped objects and for GCP resources.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	Comment string `json:"comment,omitempty"`
}

// ScalerStatusFailed represents a failed scaling operation.
type ScalerStatusFailed struct {
	Kind string `json:"kind"`
	Name string `json:"name"`

	// namespace of the scaled object. Empty for cluster-scoped objects and for GCP resources.
	// +optional
	Namespace string `json:"namespace,omitempty"`

	Reason string `json:"reason"`
}
