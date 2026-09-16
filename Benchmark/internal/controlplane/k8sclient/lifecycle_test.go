package k8sclient

import (
	"context"
	"errors"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// breakClient makes every "create" call against the given resource on a
// fake clientset fail, simulating an unreachable cluster / broken
// connection rather than a normal API error.
func breakClient(client *fake.Clientset, resource string) {
	client.PrependReactor("create", resource, func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})
}

func existingNamespace() *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: Namespace}}
}

func existingSecret() *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: PlaceholderName, Namespace: Namespace}}
}

func existingPVC() *corev1.PersistentVolumeClaim {
	return &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: PlaceholderName, Namespace: Namespace}}
}

func TestEnsureNamespace(t *testing.T) {
	t.Run("first call creates the namespace", func(t *testing.T) {
		client := fake.NewSimpleClientset()

		if err := EnsureNamespace(context.Background(), client); err != nil {
			t.Fatalf("EnsureNamespace() error = %v, want nil", err)
		}

		got, err := client.CoreV1().Namespaces().Get(context.Background(), Namespace, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("expected namespace %q to exist, got error: %v", Namespace, err)
		}
		if got.Name != Namespace {
			t.Fatalf("got namespace name %q, want %q", got.Name, Namespace)
		}
	})

	t.Run("repeat call is a no-op success", func(t *testing.T) {
		client := fake.NewSimpleClientset(existingNamespace())

		if err := EnsureNamespace(context.Background(), client); err != nil {
			t.Fatalf("EnsureNamespace() on existing namespace error = %v, want nil", err)
		}
	})

	t.Run("unreachable cluster returns a clear error", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		breakClient(client, "namespaces")

		err := EnsureNamespace(context.Background(), client)
		if err == nil {
			t.Fatal("EnsureNamespace() error = nil, want non-nil for a broken client")
		}
		if !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("error = %q, want it to name the underlying cause", err.Error())
		}
	})
}

func TestEnsurePlaceholderSecret(t *testing.T) {
	t.Run("first call creates the secret", func(t *testing.T) {
		client := fake.NewSimpleClientset()

		if err := EnsurePlaceholderSecret(context.Background(), client); err != nil {
			t.Fatalf("EnsurePlaceholderSecret() error = %v, want nil", err)
		}

		got, err := client.CoreV1().Secrets(Namespace).Get(context.Background(), PlaceholderName, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("expected secret %q to exist, got error: %v", PlaceholderName, err)
		}
		if got.StringData["placeholder"] != "unset" {
			t.Fatalf("got StringData[placeholder] = %q, want %q", got.StringData["placeholder"], "unset")
		}
	})

	t.Run("repeat call is a no-op success", func(t *testing.T) {
		client := fake.NewSimpleClientset(existingSecret())

		if err := EnsurePlaceholderSecret(context.Background(), client); err != nil {
			t.Fatalf("EnsurePlaceholderSecret() on existing secret error = %v, want nil", err)
		}
	})

	t.Run("unreachable cluster returns a clear error", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		breakClient(client, "secrets")

		err := EnsurePlaceholderSecret(context.Background(), client)
		if err == nil {
			t.Fatal("EnsurePlaceholderSecret() error = nil, want non-nil for a broken client")
		}
		if !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("error = %q, want it to name the underlying cause", err.Error())
		}
	})
}

func TestEnsurePlaceholderPVC(t *testing.T) {
	t.Run("first call creates the pvc", func(t *testing.T) {
		client := fake.NewSimpleClientset()

		if err := EnsurePlaceholderPVC(context.Background(), client); err != nil {
			t.Fatalf("EnsurePlaceholderPVC() error = %v, want nil", err)
		}

		got, err := client.CoreV1().PersistentVolumeClaims(Namespace).Get(context.Background(), PlaceholderName, metav1.GetOptions{})
		if err != nil {
			t.Fatalf("expected pvc %q to exist, got error: %v", PlaceholderName, err)
		}
		wantStorage := "1Gi"
		if gotStorage := got.Spec.Resources.Requests.Storage().String(); gotStorage != wantStorage {
			t.Fatalf("got storage request %q, want %q", gotStorage, wantStorage)
		}
	})

	t.Run("repeat call is a no-op success", func(t *testing.T) {
		client := fake.NewSimpleClientset(existingPVC())

		if err := EnsurePlaceholderPVC(context.Background(), client); err != nil {
			t.Fatalf("EnsurePlaceholderPVC() on existing pvc error = %v, want nil", err)
		}
	})

	t.Run("unreachable cluster returns a clear error", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		breakClient(client, "persistentvolumeclaims")

		err := EnsurePlaceholderPVC(context.Background(), client)
		if err == nil {
			t.Fatal("EnsurePlaceholderPVC() error = nil, want non-nil for a broken client")
		}
		if !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("error = %q, want it to name the underlying cause", err.Error())
		}
	})
}

// TestInstallSequence_StopsOnFirstFailure exercises the ordering install()
// relies on (Story 1.1's main.go calls the three Ensure* functions in
// sequence, stopping at the first error): an unreachable cluster on the
// namespace step must not leave the Secret/PVC steps attempted, matching
// the I/O matrix's "no partially-created resources" expectation as far as
// this package's responsibility goes.
func TestInstallSequence_StopsOnFirstFailure(t *testing.T) {
	client := fake.NewSimpleClientset()
	breakClient(client, "namespaces")

	ctx := context.Background()
	var calledSecret, calledPVC bool

	steps := []func(context.Context, kubernetes.Interface) error{
		EnsureNamespace,
		func(ctx context.Context, c kubernetes.Interface) error {
			calledSecret = true
			return EnsurePlaceholderSecret(ctx, c)
		},
		func(ctx context.Context, c kubernetes.Interface) error {
			calledPVC = true
			return EnsurePlaceholderPVC(ctx, c)
		},
	}

	var firstErr error
	for _, step := range steps {
		if err := step(ctx, client); err != nil {
			firstErr = err
			break
		}
	}

	if firstErr == nil {
		t.Fatal("expected the sequence to fail on the namespace step")
	}
	if calledSecret || calledPVC {
		t.Fatal("expected the sequence to stop before the secret/pvc steps")
	}
}
