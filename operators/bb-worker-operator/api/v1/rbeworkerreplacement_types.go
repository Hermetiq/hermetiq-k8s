/*
Copyright 2026.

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

package v1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// RbeWorkerReplacementSpec identifies a single pod in this namespace.
// A retry can never retarget a new pod with the same name.
// +kubebuilder:validation:XValidation:rule="self == oldSelf",message="replacement target is immutable"
type RbeWorkerReplacementSpec struct {
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	WorkerName string `json:"workerName"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	WorkerUID string `json:"workerUID"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	PodName string `json:"podName"`
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	PodUID string `json:"podUID"`
	// ProjectID scopes dashboard status and never selects a namespace or scheduler.
	// +kubebuilder:validation:MaxLength=253
	ProjectID string `json:"projectID,omitempty"`
}

// RbeWorkerReplacementStatus records the verified identities before draining
// so a new leader can resume without assuming a previous RPC succeeded.
type RbeWorkerReplacementStatus struct {
	// +kubebuilder:validation:Enum=checking;draining;replacing;verifying;succeeded;failed
	Phase            string       `json:"phase,omitempty"`
	Message          string       `json:"message,omitempty"`
	ReplacementPod   string       `json:"replacementPod,omitempty"`
	WorkerGeneration int64        `json:"workerGeneration,omitempty"`
	DeploymentUID    string       `json:"deploymentUID,omitempty"`
	NodeName         string       `json:"nodeName,omitempty"`
	PreviousPodUIDs  []string     `json:"previousPodUIDs,omitempty"`
	CompletedAt      *metav1.Time `json:"completedAt,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Worker",type=string,JSONPath=".spec.workerName"
// +kubebuilder:printcolumn:name="Pod",type=string,JSONPath=".spec.podName"
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=".status.phase"
// +kubebuilder:printcolumn:name="Replacement",type=string,JSONPath=".status.replacementPod"

// RbeWorkerReplacement is the Schema for the rbeworkerreplacements API
type RbeWorkerReplacement struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of RbeWorkerReplacement
	// +required
	Spec RbeWorkerReplacementSpec `json:"spec"`

	// status defines the observed state of RbeWorkerReplacement
	// +optional
	Status RbeWorkerReplacementStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// RbeWorkerReplacementList contains a list of RbeWorkerReplacement
type RbeWorkerReplacementList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []RbeWorkerReplacement `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &RbeWorkerReplacement{}, &RbeWorkerReplacementList{})
		return nil
	})
}
