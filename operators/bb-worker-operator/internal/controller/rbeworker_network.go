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
	"math"
	"path"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	bbv1 "hermetiq.com/bb-worker/api/v1"
)

const (
	// actionNetworkAnnotation marks pods whose actions are isolated so audits
	// can find them. Only the operator sets it.
	actionNetworkAnnotation = "bb.hermetiq.com/action-network"
	// runnerNetworkInstallerImageKey is the common ConfigMap key for the
	// installer image that also provides bb_runner_network.
	runnerNetworkInstallerImageKey = "runnerNetworkInstallerImage"
	runnerNetworkBinary            = "/bb/bb_runner_network"
	runnerNetworkUIDFlag           = "--uid"
	conditionActionNetworkIsolated = "ActionNetworkIsolated"
	reasonIsolated                 = "Isolated"
	reasonRolloutInProgress        = "RolloutInProgress"
	reasonRolloutFailed            = "RolloutFailed"
	actionNetworkField             = "spec.runner.actionNetwork.mode loopback-only"
	defaultActionUserID            = int64(65534)
	defaultActionGroupID           = int64(0)
	// UID and GID 4294967295 mean "unchanged" to setresuid/setresgid.
	maxActionID     = int64(math.MaxUint32 - 1)
	allCapabilities = corev1.Capability("ALL")
)

// runnerBootstrapCapabilities are the only capabilities the isolated runner
// container starts with. bb_runner_network drops NET_ADMIN and SETPCAP before
// it execs bb_runner, which keeps SETUID, SETGID and KILL to start and cancel
// actions.
var runnerBootstrapCapabilities = []corev1.Capability{"NET_ADMIN", "SETPCAP", "SETUID", "SETGID", "KILL"}

func isolatesActionNetwork(worker *bbv1.RbeWorker) bool {
	network := worker.Spec.Runner.ActionNetwork
	return network != nil && network.Mode == bbv1.ActionNetworkLoopbackOnly
}

// actionCredentials returns the user and group isolated actions run as: the
// generated runner config's runCommandsAs, or UID 65534 and GID 0.
func actionCredentials(worker *bbv1.RbeWorker) bbv1.RunCommandsAsSpec {
	if generated := worker.Spec.Config.Generated; generated != nil && generated.Runner.RunCommandsAs != nil {
		return *generated.Runner.RunCommandsAs
	}
	return bbv1.RunCommandsAsSpec{UserID: defaultActionUserID, GroupID: defaultActionGroupID}
}

func actionNetworkSpecError(format string, args ...any) error {
	return &configNotReadyError{
		reason:  reasonSpecInvalid,
		message: fmt.Sprintf(format, args...),
	}
}

// validateActionNetwork repeats the CRD's CEL rules, for API servers that
// still serve an older CRD, and checks what CEL cannot see.
func validateActionNetwork(worker *bbv1.RbeWorker) error {
	if _, present := worker.Spec.Pod.Annotations[actionNetworkAnnotation]; present {
		return actionNetworkSpecError("spec.pod.annotations[%q] is reserved; set spec.runner.actionNetwork.mode instead", actionNetworkAnnotation)
	}
	if network := worker.Spec.Runner.ActionNetwork; network != nil {
		switch network.Mode {
		case "", bbv1.ActionNetworkUnrestricted, bbv1.ActionNetworkLoopbackOnly:
		default:
			return actionNetworkSpecError("spec.runner.actionNetwork.mode must be %q or %q, got %q", bbv1.ActionNetworkUnrestricted, bbv1.ActionNetworkLoopbackOnly, network.Mode)
		}
	}
	if !isolatesActionNetwork(worker) {
		return nil
	}
	generated := worker.Spec.Config.Generated
	if generated == nil {
		return actionNetworkSpecError("%s requires spec.config.generated", actionNetworkField)
	}
	if worker.Spec.Docker.Mode != "" && worker.Spec.Docker.Mode != bbv1.DockerModeDisabled {
		return actionNetworkSpecError("%s requires spec.docker.mode disabled", actionNetworkField)
	}
	if !runnerInstallerEnabled(worker) {
		return actionNetworkSpecError("%s requires spec.runner.installerEnabled; the installer must provide bb_runner_network", actionNetworkField)
	}
	if len(worker.Spec.Runner.Command) != 0 || len(worker.Spec.Runner.Args) != 0 {
		return actionNetworkSpecError("%s cannot be combined with spec.runner.command or spec.runner.args", actionNetworkField)
	}
	if worker.Spec.Pod.HostUsers != nil && !*worker.Spec.Pod.HostUsers {
		return actionNetworkSpecError("%s cannot be combined with spec.pod.hostUsers=false (action socket UIDs must not be remapped)", actionNetworkField)
	}
	for _, item := range normalizedItems(generated.CommonItems, nil) {
		if path.Clean(item.Path) == generatedWorkerCommonKey {
			return actionNetworkSpecError("%s cannot override %s through spec.config.generated.commonItems", actionNetworkField, generatedWorkerCommonKey)
		}
	}
	if err := validateActionCredentials(worker); err != nil {
		return err
	}
	if err := validateIsolatedRunnerSecurityContext(worker.Spec.Runner.SecurityContext); err != nil {
		return err
	}
	return validateIsolatedRunnerMounts(worker.Spec.Runner.ExtraVolumeMounts)
}

func validateActionCredentials(worker *bbv1.RbeWorker) error {
	credentials := actionCredentials(worker)
	if credentials.UserID < 1 || credentials.UserID > maxActionID {
		return actionNetworkSpecError("%s requires spec.config.generated.runner.runCommandsAs.userID between 1 and %d", actionNetworkField, maxActionID)
	}
	if credentials.GroupID < 0 || credentials.GroupID > maxActionID {
		return actionNetworkSpecError("%s requires spec.config.generated.runner.runCommandsAs.groupID between 0 and %d", actionNetworkField, maxActionID)
	}
	// The rule matches every socket the action UID owns in the pod's network
	// namespace, so bb_worker must not share it.
	var workerUserID *int64
	if podContext := worker.Spec.Pod.SecurityContext; podContext != nil {
		workerUserID = podContext.RunAsUser
	}
	if workerContext := worker.Spec.Worker.SecurityContext; workerContext != nil && workerContext.RunAsUser != nil {
		workerUserID = workerContext.RunAsUser
	}
	if workerUserID != nil && *workerUserID == credentials.UserID {
		return actionNetworkSpecError("%s requires the worker container to use a different UID from action UID %d", actionNetworkField, credentials.UserID)
	}
	return nil
}

// validateIsolatedRunnerSecurityContext rejects settings that would raise the
// runner's privileges. The operator replaces the runner's user, group and
// capabilities, so silently dropping these would hide a conflicting request.
func validateIsolatedRunnerSecurityContext(securityContext *corev1.SecurityContext) error {
	if securityContext == nil {
		return nil
	}
	if boolValue(securityContext.Privileged, false) {
		return actionNetworkSpecError("%s cannot be combined with spec.runner.securityContext.privileged true", actionNetworkField)
	}
	if boolValue(securityContext.AllowPrivilegeEscalation, false) {
		return actionNetworkSpecError("%s cannot be combined with spec.runner.securityContext.allowPrivilegeEscalation true", actionNetworkField)
	}
	if capabilities := securityContext.Capabilities; capabilities != nil {
		for _, capability := range capabilities.Add {
			name := corev1.Capability(strings.TrimPrefix(strings.ToUpper(string(capability)), "CAP_"))
			if !slices.Contains(runnerBootstrapCapabilities, name) {
				return actionNetworkSpecError("%s cannot add capability %q through spec.runner.securityContext; the operator manages the runner's capabilities", actionNetworkField, capability)
			}
		}
	}
	return nil
}

// validateIsolatedRunnerMounts keeps the launcher and generated config on the
// paths the operator manages. The installer runs as UID 65534, the default
// action UID, so a second, writable mount of the bb volume would let actions
// replace the launcher that the next runner start executes as root.
func validateIsolatedRunnerMounts(mounts []corev1.VolumeMount) error {
	for _, mount := range mounts {
		if mount.Name == volumeBB {
			return actionNetworkSpecError("%s cannot mount the %q volume through spec.runner.extraVolumeMounts", actionNetworkField, volumeBB)
		}
		mountPath := path.Clean(mount.MountPath)
		for _, protected := range []string{bbMountPath, configMountPath} {
			if mountPath == "/" || mountPath == protected || strings.HasPrefix(mountPath, protected+"/") || strings.HasPrefix(protected, mountPath+"/") {
				return actionNetworkSpecError("%s cannot shadow %s through spec.runner.extraVolumeMounts", actionNetworkField, protected)
			}
		}
	}
	return nil
}

func actionNetworkPodAnnotations(worker *bbv1.RbeWorker) map[string]string {
	if !isolatesActionNetwork(worker) {
		return nil
	}
	return map[string]string{actionNetworkAnnotation: string(bbv1.ActionNetworkLoopbackOnly)}
}

// runnerSecurityContext starts an isolated runner as root with only the
// capabilities bb_runner_network needs. Other settings, such as
// readOnlyRootFilesystem and seccompProfile, are kept.
func runnerSecurityContext(worker *bbv1.RbeWorker) *corev1.SecurityContext {
	if !isolatesActionNetwork(worker) {
		return worker.Spec.Runner.SecurityContext
	}
	securityContext := worker.Spec.Runner.SecurityContext.DeepCopy()
	if securityContext == nil {
		securityContext = &corev1.SecurityContext{}
	}
	securityContext.RunAsUser = int64Ptr(0)
	securityContext.RunAsGroup = int64Ptr(0)
	securityContext.RunAsNonRoot = new(false)
	securityContext.AllowPrivilegeEscalation = new(false)
	securityContext.Privileged = new(false)
	securityContext.Capabilities = &corev1.Capabilities{
		Drop: []corev1.Capability{allCapabilities},
		Add:  slices.Clone(runnerBootstrapCapabilities),
	}
	return securityContext
}

type conditionState struct {
	status  metav1.ConditionStatus
	reason  string
	message string
}

// actionNetworkIsolation reports whether every pod runs the current template.
// Pods from an earlier template may still run actions without the policy, so
// requesting isolation is only complete once none are left. Pods of the current
// template that are still starting do not matter: they cannot run actions
// before bb_runner_network has installed the policy.
func actionNetworkIsolation(deployment *appsv1.Deployment) conditionState {
	status := deployment.Status
	if status.ObservedGeneration < deployment.Generation {
		return conditionState{metav1.ConditionFalse, reasonRolloutInProgress, "Deployment controller has not observed the current pod template"}
	}
	if status.UpdatedReplicas == status.Replicas {
		return conditionState{metav1.ConditionTrue, reasonIsolated, "Every pod runs the current action network policy"}
	}
	for _, condition := range status.Conditions {
		if (condition.Type == appsv1.DeploymentProgressing && condition.Status == corev1.ConditionFalse) ||
			(condition.Type == appsv1.DeploymentReplicaFailure && condition.Status == corev1.ConditionTrue) {
			return conditionState{metav1.ConditionFalse, reasonRolloutFailed, fmt.Sprintf("Deployment rollout failed (%s): %s", condition.Reason, condition.Message)}
		}
	}
	return conditionState{
		metav1.ConditionFalse, reasonRolloutInProgress,
		fmt.Sprintf("%d of %d pods run the current action network policy", status.UpdatedReplicas, status.Replicas),
	}
}
