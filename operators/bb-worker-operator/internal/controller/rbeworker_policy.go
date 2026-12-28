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

package controller

import (
	"fmt"
	pathpkg "path"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

const (
	// policyWildcard in an allowlist permits any name.
	policyWildcard = "*"

	defaultServiceAccountName        = "default"
	triggerAuthenticationKind        = "TriggerAuthentication"
	clusterTriggerAuthenticationKind = "ClusterTriggerAuthentication"
	defaultFUSEDevicePath            = "/dev/fuse"
)

// SpecPolicy holds operator-level limits on what an RbeWorker may put into the
// pods and ScaledObjects the operator writes with its own credentials. The
// zero value is the most restrictive policy; each field widens it.
//
// The operator's built-in containers (runner installer, volume-init,
// fuse-cleanup and dind) and the worker and runner containers are not limited
// here: documented pools need privileged worker and runner containers for
// FUSE and Docker. Namespace Pod Security admission still applies to every
// generated pod.
type SpecPolicy struct {
	// ScaleDownProtection allows pools to use the operator's configured
	// BuildQueueState client and pod annotation permissions.
	ScaleDownProtection bool

	// OperatorServiceAccount and OperatorNamespace identify the operator's own
	// ServiceAccount. An RbeWorker may never run as it, whatever
	// AllowedServiceAccounts says. An empty namespace matches every namespace.
	OperatorServiceAccount string
	OperatorNamespace      string

	// AllowedServiceAccounts lists the ServiceAccount names worker pods may
	// run as besides "default", and the ServiceAccounts (including "default")
	// whose token may be mounted, with automountServiceAccountToken: true or a
	// projected serviceAccountToken volume. "*" allows any.
	AllowedServiceAccounts []string

	// AllowPrivilegedExtraContainers permits privileged mode, added Linux
	// capabilities and non-default procMount in spec.pod.extraContainers and
	// extraInitContainers.
	AllowPrivilegedExtraContainers bool

	// AllowedHostPathPrefixes lists the node paths that hostPath volumes in
	// spec.pod.extraVolumes, spec.storage.workerVolume, spec.storage.casVolume,
	// spec.docker.dind.storageVolume and spec.storage.fuse may use. A prefix
	// matches itself and paths below it. spec.storage.fuse at /dev/fuse with
	// type CharDevice is always allowed.
	AllowedHostPathPrefixes []string

	// AllowedClusterTriggerAuthentications lists the KEDA
	// ClusterTriggerAuthentication names autoscaling triggers may reference.
	// "*" allows any. Namespaced TriggerAuthentications are always allowed.
	AllowedClusterTriggerAuthentications []string
}

func policyError(format string, args ...any) error {
	return &configNotReadyError{reason: reasonSpecInvalid, message: fmt.Sprintf(format, args...)}
}

func allowlisted(list []string, name string) bool {
	return slices.Contains(list, policyWildcard) || slices.Contains(list, name)
}

func validatePodPolicy(worker *bbv1.RbeWorker, policy SpecPolicy) error {
	if err := validateServiceAccountPolicy(worker, policy); err != nil {
		return err
	}
	if !policy.AllowPrivilegedExtraContainers {
		for _, group := range []struct {
			field      string
			containers []corev1.Container
		}{
			{"spec.pod.extraInitContainers", worker.Spec.Pod.ExtraInitContainers},
			{"spec.pod.extraContainers", worker.Spec.Pod.ExtraContainers},
		} {
			for _, container := range group.containers {
				if err := validateExtraContainerSecurity(group.field, container); err != nil {
					return err
				}
			}
		}
	}
	return validateHostPathPolicy(worker, policy)
}

func validateServiceAccountPolicy(worker *bbv1.RbeWorker, policy SpecPolicy) error {
	name := worker.Spec.Pod.ServiceAccountName
	effective := defaultString(name, defaultServiceAccountName)
	if policy.OperatorServiceAccount != "" && effective == policy.OperatorServiceAccount &&
		(policy.OperatorNamespace == "" || policy.OperatorNamespace == worker.Namespace) {
		return policyError("spec.pod.serviceAccountName %q is the operator's own ServiceAccount and is never allowed", effective)
	}
	if effective != defaultServiceAccountName && !allowlisted(policy.AllowedServiceAccounts, effective) {
		return policyError("spec.pod.serviceAccountName %q is not allowed by the operator (--allowed-pod-service-accounts)", effective)
	}
	if boolValue(worker.Spec.Pod.AutomountServiceAccountToken, false) && !allowlisted(policy.AllowedServiceAccounts, effective) {
		return policyError("spec.pod.automountServiceAccountToken for ServiceAccount %q is not allowed by the operator (--allowed-pod-service-accounts)", effective)
	}
	// A projected serviceAccountToken source mounts a token for the same
	// ServiceAccount regardless of automountServiceAccountToken.
	if !allowlisted(policy.AllowedServiceAccounts, effective) {
		for _, volume := range workerVolumeSources(worker) {
			if projectsServiceAccountToken(volume.source) {
				return policyError("%s projects a ServiceAccount token for %q, which is not allowed by the operator (--allowed-pod-service-accounts)", volume.field, effective)
			}
		}
	}
	return nil
}

type namedVolumeSource struct {
	field  string
	source *corev1.VolumeSource
}

// workerVolumeSources lists every volume source an RbeWorker can place in the
// generated pod, with the spec field it came from.
func workerVolumeSources(worker *bbv1.RbeWorker) []namedVolumeSource {
	sources := []namedVolumeSource{
		{"spec.storage.workerVolume", worker.Spec.Storage.WorkerVolume},
		{"spec.storage.casVolume", worker.Spec.Storage.CASVolume},
	}
	if dind := worker.Spec.Docker.Dind; dind != nil {
		sources = append(sources, namedVolumeSource{"spec.docker.dind.storageVolume", dind.StorageVolume})
	}
	for i := range worker.Spec.Pod.ExtraVolumes {
		volume := &worker.Spec.Pod.ExtraVolumes[i]
		sources = append(sources, namedVolumeSource{fmt.Sprintf("spec.pod.extraVolumes[%s]", volume.Name), &volume.VolumeSource})
	}
	return sources
}

func projectsServiceAccountToken(source *corev1.VolumeSource) bool {
	if source == nil || source.Projected == nil {
		return false
	}
	for _, projection := range source.Projected.Sources {
		if projection.ServiceAccountToken != nil {
			return true
		}
	}
	return false
}

func validateExtraContainerSecurity(field string, container corev1.Container) error {
	securityContext := container.SecurityContext
	if securityContext == nil {
		return nil
	}
	if boolValue(securityContext.Privileged, false) {
		return policyError("%s %q must not be privileged (--allow-privileged-extra-containers)", field, container.Name)
	}
	if securityContext.Capabilities != nil && len(securityContext.Capabilities.Add) > 0 {
		return policyError("%s %q must not add Linux capabilities (--allow-privileged-extra-containers)", field, container.Name)
	}
	if securityContext.ProcMount != nil && *securityContext.ProcMount != corev1.DefaultProcMount {
		return policyError("%s %q must not set procMount %q (--allow-privileged-extra-containers)", field, container.Name, *securityContext.ProcMount)
	}
	return nil
}

func containsDotDotSegment(path string) bool {
	return slices.Contains(strings.Split(path, "/"), "..")
}

func validateHostPathPolicy(worker *bbv1.RbeWorker, policy SpecPolicy) error {
	if fuse := worker.Spec.Storage.FUSE; fuse != nil {
		path := defaultString(fuse.Path, defaultFUSEDevicePath)
		fuseType := fuse.Type
		if fuseType == "" {
			fuseType = corev1.HostPathCharDev
		}
		if containsDotDotSegment(path) || pathpkg.Clean(path) != defaultFUSEDevicePath {
			if err := validateHostPath(policy, "spec.storage.fuse.path", path); err != nil {
				return err
			}
		} else if fuseType != corev1.HostPathCharDev {
			if err := validateHostPath(policy, "spec.storage.fuse.path", path); err != nil {
				return policyError("spec.storage.fuse.type %q at %s requires --allowed-host-path-prefixes (only %q is allowed by default)", fuse.Type, defaultFUSEDevicePath, corev1.HostPathCharDev)
			}
		}
	}
	for _, volume := range workerVolumeSources(worker) {
		if volume.source != nil && volume.source.HostPath != nil {
			if err := validateHostPath(policy, volume.field+".hostPath.path", volume.source.HostPath.Path); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateHostPath(policy SpecPolicy, field, path string) error {
	if containsDotDotSegment(path) {
		return policyError("%s %q must not contain '..'", field, path)
	}
	if strings.HasPrefix(path, "/") {
		clean := pathpkg.Clean(path)
		for _, prefix := range policy.AllowedHostPathPrefixes {
			if containsDotDotSegment(prefix) {
				continue
			}
			prefix = pathpkg.Clean(prefix)
			if !strings.HasPrefix(prefix, "/") {
				continue
			}
			if prefix == "/" || clean == prefix || strings.HasPrefix(clean, prefix+"/") {
				return nil
			}
		}
	}
	return policyError("%s %q is not under a hostPath prefix allowed by the operator (--allowed-host-path-prefixes)", field, path)
}

func validateTriggerAuthenticationPolicy(field string, ref *bbv1.KEDAAuthenticationRef, policy SpecPolicy) error {
	if ref == nil {
		return nil
	}
	if strings.TrimSpace(ref.Name) == "" {
		return policyError("%s.name is required", field)
	}
	switch ref.Kind {
	case "", triggerAuthenticationKind:
		return nil
	case clusterTriggerAuthenticationKind:
		if allowlisted(policy.AllowedClusterTriggerAuthentications, ref.Name) {
			return nil
		}
		return policyError("%s references ClusterTriggerAuthentication %q, which the operator does not allow (--allowed-cluster-trigger-authentications)", field, ref.Name)
	default:
		return policyError("%s.kind %q must be %s or %s", field, ref.Kind, triggerAuthenticationKind, clusterTriggerAuthenticationKind)
	}
}
