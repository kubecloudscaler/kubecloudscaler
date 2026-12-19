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

package v1alpha3

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/kubecloudscaler/kubecloudscaler/api/common"
)

// EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!
// NOTE: json tags are required.  Any new fields you add must have json tags for the fields to be serialized.

// FlowSpec defines the desired state of Flow
type FlowSpec struct {
	// Time period to scale
	Periods []common.ScalerPeriod `json:"periods"`
	// Resources
	Resources Resources `json:"resources"`
	Flows     []Flows   `json:"flows,omitempty"`
}

// Resources defines the configuration for managed resources in a flow.
type Resources struct {
	K8s []K8sResource `json:"k8s,omitempty"`
	Gcp []GcpResource `json:"gcp,omitempty"`
}

// K8sResource defines a Kubernetes resource configuration in a flow.
type K8sResource struct {
	// Name is used both as an identifier inside the Flow spec and as a component of the
	// generated child K8s CR name. It must be a DNS-1123 label.
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:MaxLength=63
	Name      string           `json:"name"`
	Resources common.Resources `json:"resources"`
	Config    K8sConfig        `json:"config,omitempty"`
}

// GcpResource defines a GCP resource configuration in a flow.
type GcpResource struct {
	// Name is used both as an identifier inside the Flow spec and as a component of the
	// generated child Gcp CR name. It must be a DNS-1123 label.
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:MaxLength=63
	Name      string           `json:"name"`
	Resources common.Resources `json:"resources"`
	Config    GcpConfig        `json:"config,omitempty"`
}

// Flows defines a flow configuration with period and resources.
type Flows struct {
	PeriodName string         `json:"periodName"`
	Resources  []FlowResource `json:"resources"`
}

// FlowResource defines a resource within a flow.
type FlowResource struct {
	// Name must match a K8sResource or GcpResource declared in spec.resources. Constrained
	// to DNS-1123 label syntax to keep generated child CR names valid.
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:MaxLength=63
	Name string `json:"name"`

	// StartTimeDelay is the duration to delay the start of the period
	// It is a duration in minutes
	// It is optional and if not provided, the period will start at the start time of the period
	// +kubebuilder:validation:Pattern=`^\d*m$`
	// +kubebuilder:default:="0m"
	StartTimeDelay string `json:"startTimeDelay,omitempty"`

	// EndTimeDelay is the duration to delay the end of the period
	// It is a duration in minutes
	// It is optional and if not provided, the period will end at the end time of the period
	// +kubebuilder:validation:Pattern=`^\d*m$`
	// +kubebuilder:default:="0m"
	EndTimeDelay string `json:"endTimeDelay,omitempty"`
}

// FlowStatus defines the observed state of Flow.
type FlowStatus struct {
	// observedGeneration is the spec generation last reconciled.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`

	// conditions describe the Flow health. The only type is Ready.
	// +listType=map
	// +listMapKey=type
	// +optional
	// +patchMergeKey=type
	// +patchStrategy=merge
	Conditions []metav1.Condition `json:"conditions,omitempty" patchStrategy:"merge" patchMergeKey:"type"`

	// currentPeriod is the parent window, before per-resource delays.
	// +optional
	CurrentPeriod *FlowPeriodStatus `json:"currentPeriod,omitempty"`

	// resources is the latest observation of each owned child. Replaced as a whole.
	// +listType=atomic
	// +optional
	Resources []FlowResourceStatus `json:"resources,omitempty"`
}

// FlowPeriodStatus defines the current parent period status for a Flow.
type FlowPeriodStatus struct {
	Name string `json:"name,omitempty"`
	// +kubebuilder:validation:Enum=up;down;noaction
	Type string `json:"type,omitempty"`
}

// FlowResourceStatus is the latest observation of one owned child of a Flow.
type FlowResourceStatus struct {
	// name is the spec.resources.*.name, not the generated child CR name.
	Name string `json:"name"`
	// kind is "K8s" or "Gcp".
	// +kubebuilder:validation:Enum=K8s;Gcp
	Kind string `json:"kind"`
	// +kubebuilder:validation:Enum=up;down;noaction
	PeriodType string `json:"periodType,omitempty"`
	PeriodName string `json:"periodName,omitempty"`
	// ready mirrors the child Ready condition status. Empty when the child has no Ready condition yet.
	// +kubebuilder:validation:Enum=True;False;Unknown
	Ready metav1.ConditionStatus `json:"ready,omitempty"`
	// +kubebuilder:validation:Minimum=0
	SuccessCount int32 `json:"successCount,omitempty"`
	// +kubebuilder:validation:Minimum=0
	FailedCount int32 `json:"failedCount,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster
// +kubebuilder:printcolumn:name="Ready",type="string",JSONPath=".status.conditions[?(@.type==\"Ready\")].status"
// +kubebuilder:printcolumn:name="Period",type="string",JSONPath=".status.currentPeriod.type"
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp"

// Flow is the Schema for the flows API
type Flow struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty,omitzero"`

	// spec defines the desired state of Flow
	// +required
	Spec FlowSpec `json:"spec"`

	// status defines the observed state of Flow
	// +optional
	Status FlowStatus `json:"status,omitempty,omitzero"`
}

// +kubebuilder:object:root=true

// FlowList contains a list of Flow
type FlowList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Flow `json:"items"`
}
