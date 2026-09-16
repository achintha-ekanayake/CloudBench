// Package k8sclient is the control-plane's client-go adapter. It is the only
// package that talks to the Kubernetes API directly (AD-10).
package k8sclient

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	resource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Namespace is the Kubernetes namespace the benchmark's resources live in.
const Namespace = "cloudbench"

// PlaceholderName is the name shared by the placeholder Secret and PVC that
// install() creates. Both are throwaway: nothing in this story reads or
// mounts them, and Epic 2 is expected to delete and replace them (not extend
// them) once real datastore credentials/storage are known. See the spec's
// Design Notes for spec-1-1-install-cluster-prerequisites.
const PlaceholderName = "cloudbench-placeholder"

// placeholderPVCSize is the storage request for the placeholder PVC. It is
// arbitrary — nothing consumes this volume in this story.
const placeholderPVCSize = "1Gi"

// EnsureNamespace creates the cloudbench namespace if it does not already
// exist. It is idempotent: a namespace that already exists is treated as
// success, not an error.
func EnsureNamespace(ctx context.Context, client kubernetes.Interface) error {
	ns := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: Namespace,
		},
	}

	_, err := client.CoreV1().Namespaces().Create(ctx, ns, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("ensure namespace %q: %w", Namespace, err)
	}
	return nil
}

// EnsurePlaceholderSecret creates the cloudbench-placeholder Secret in the
// cloudbench namespace if it does not already exist. It is idempotent: a
// Secret that already exists is treated as success, not an error.
//
// The Secret holds a single unused key and is expected to be replaced (not
// extended) once Epic 2 defines real datastore credentials.
func EnsurePlaceholderSecret(ctx context.Context, client kubernetes.Interface) error {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      PlaceholderName,
			Namespace: Namespace,
		},
		StringData: map[string]string{
			"placeholder": "unset",
		},
	}

	_, err := client.CoreV1().Secrets(Namespace).Create(ctx, secret, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("ensure placeholder secret %q: %w", PlaceholderName, err)
	}
	return nil
}

// EnsurePlaceholderPVC creates the cloudbench-placeholder PersistentVolumeClaim
// in the cloudbench namespace if it does not already exist. It is idempotent:
// a PVC that already exists is treated as success, not an error.
//
// The PVC requests 1Gi on the cluster's default StorageClass and is expected
// to be replaced (not extended) once Epic 2 defines real storage needs.
func EnsurePlaceholderPVC(ctx context.Context, client kubernetes.Interface) error {
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:      PlaceholderName,
			Namespace: Namespace,
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{
				corev1.ReadWriteOnce,
			},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: resource.MustParse(placeholderPVCSize),
				},
			},
			// StorageClassName left nil so the cluster's default StorageClass
			// is used, per the spec's prerequisite-scope decision.
		},
	}

	_, err := client.CoreV1().PersistentVolumeClaims(Namespace).Create(ctx, pvc, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("ensure placeholder pvc %q: %w", PlaceholderName, err)
	}
	return nil
}
