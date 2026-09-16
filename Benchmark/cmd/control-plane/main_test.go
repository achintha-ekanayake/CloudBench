package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// breakClient makes every "create" call against the given resource on a
// fake clientset fail, simulating an unreachable cluster / broken
// connection (mirrors k8sclient's lifecycle_test.go helper).
func breakClient(client *fake.Clientset, resource string) {
	client.PrependReactor("create", resource, func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})
}

func TestInstallWith_Success(t *testing.T) {
	client := fake.NewSimpleClientset()

	if err := installWith(context.Background(), client); err != nil {
		t.Fatalf("installWith() error = %v, want nil", err)
	}
}

func TestInstallWith_StopsOnFirstFailure(t *testing.T) {
	client := fake.NewSimpleClientset()
	// Break the namespace step only; if the sequencing is correct, the
	// secret/pvc steps are never attempted, so breaking those resources
	// too would never be exercised.
	breakClient(client, "namespaces")

	err := installWith(context.Background(), client)
	if err == nil {
		t.Fatal("installWith() error = nil, want non-nil when the namespace step fails")
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("error = %q, want it to name the underlying cause", err.Error())
	}

	// The secret must not have been created, confirming the sequence
	// stopped instead of continuing past the namespace failure.
	secrets, listErr := client.CoreV1().Secrets("cloudbench").List(context.Background(), metav1.ListOptions{})
	if listErr != nil {
		t.Fatalf("unexpected error listing secrets: %v", listErr)
	}
	if len(secrets.Items) != 0 {
		t.Fatalf("expected no secrets to be created, got %d", len(secrets.Items))
	}
}

func TestRun_NoArgs(t *testing.T) {
	err := run(nil)
	if err == nil {
		t.Fatal("run(nil) error = nil, want a usage error")
	}
}

func TestRun_UnknownCommand(t *testing.T) {
	err := run([]string{"bogus"})
	if err == nil {
		t.Fatal(`run([]string{"bogus"}) error = nil, want an unknown-command error`)
	}
	if !strings.Contains(err.Error(), `"bogus"`) {
		t.Fatalf("error = %q, want it to name the unknown command", err.Error())
	}
}

func TestRun_LifecycleWithoutInstall(t *testing.T) {
	err := run([]string{"lifecycle"})
	if err == nil {
		t.Fatal(`run([]string{"lifecycle"}) error = nil, want a usage error`)
	}
	if !strings.Contains(err.Error(), "usage") {
		t.Fatalf("error = %q, want a usage message", err.Error())
	}
}

func TestRun_LifecycleUnknownSubcommand(t *testing.T) {
	err := run([]string{"lifecycle", "bogus"})
	if err == nil {
		t.Fatal(`run([]string{"lifecycle", "bogus"}) error = nil, want a usage error`)
	}
}

func TestRun_Serve(t *testing.T) {
	err := run([]string{"serve"})
	if err == nil {
		t.Fatal(`run([]string{"serve"}) error = nil, want "not yet implemented"`)
	}
	if !strings.Contains(err.Error(), "not yet implemented") {
		t.Fatalf("error = %q, want it to say not yet implemented", err.Error())
	}
}

func TestRunLifecycle_RejectsTrailingArgs(t *testing.T) {
	err := runLifecycle([]string{"install", "unexpected"})
	if err == nil {
		t.Fatal(`runLifecycle([]string{"install", "unexpected"}) error = nil, want an error for the trailing argument`)
	}
}
