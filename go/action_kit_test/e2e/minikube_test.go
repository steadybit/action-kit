// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 Steadybit GmbH

package e2e

import (
	"testing"

	"github.com/stretchr/testify/assert"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
)

func rolledOut(replicas int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		Spec:   appsv1.DeploymentSpec{Replicas: &replicas},
		Status: appsv1.DeploymentStatus{Replicas: replicas, UpdatedReplicas: replicas},
	}
}

func inPhase(name string, phase corev1.PodPhase) corev1.Pod {
	p := pod(name, phase == corev1.PodRunning, false)
	p.Status.Phase = phase
	return p
}

func TestDeploymentPodsInPhase_not_before_the_pods_exist(t *testing.T) {
	_, done := deploymentPodsInPhase(rolledOut(2), nil, corev1.PodRunning)
	assert.False(t, done)

	_, done = deploymentPodsInPhase(rolledOut(2), []corev1.Pod{inPhase("a", corev1.PodRunning)}, corev1.PodRunning)
	assert.False(t, done)
}

func TestDeploymentPodsInPhase_not_before_the_rollout(t *testing.T) {
	running := []corev1.Pod{inPhase("a", corev1.PodRunning), inPhase("b", corev1.PodRunning)}

	notUpdated := rolledOut(2)
	notUpdated.Status.UpdatedReplicas = 1
	_, done := deploymentPodsInPhase(notUpdated, running, corev1.PodRunning)
	assert.False(t, done)

	notObserved := rolledOut(2)
	notObserved.Generation = 2
	notObserved.Status.ObservedGeneration = 1
	_, done = deploymentPodsInPhase(notObserved, running, corev1.PodRunning)
	assert.False(t, done)
}

func TestDeploymentPodsInPhase_waits_for_pods_in_other_phases(t *testing.T) {
	_, done := deploymentPodsInPhase(rolledOut(2), []corev1.Pod{inPhase("a", corev1.PodRunning), inPhase("b", corev1.PodPending)}, corev1.PodRunning)
	assert.False(t, done)
}

func TestDeploymentPodsInPhase_ignores_extra_pods_matching_the_selector(t *testing.T) {
	pods, done := deploymentPodsInPhase(rolledOut(2), []corev1.Pod{inPhase("a", corev1.PodRunning), inPhase("evicted", corev1.PodFailed), inPhase("b", corev1.PodRunning)}, corev1.PodRunning)

	assert.True(t, done)
	assert.Len(t, pods, 2)
}

func TestNotDeleting_drops_pods_being_deleted(t *testing.T) {
	pods := notDeleting([]corev1.Pod{pod("old", true, true), pod("new", true, false)})

	assert.Len(t, pods, 1)
	assert.Equal(t, "new", pods[0].Name)
}
