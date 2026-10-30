package k8sclient

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// autoscalerOwnedMarker builds the marker ConfigMap directly, so a test
// can seed a state the exported setters would never produce -- notably a
// malformed one.
func autoscalerOwnedMarker(data map[string]string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: AutoscalerOwnedConfigMapName, Namespace: Namespace},
		Data:       data,
	}
}

// getMarker fetches the marker ConfigMap, failing the test if it is absent.
func getMarker(t *testing.T, client *fake.Clientset) *corev1.ConfigMap {
	t.Helper()
	cm, err := client.CoreV1().ConfigMaps(Namespace).Get(context.Background(), AutoscalerOwnedConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("marker configmap %q not found: %v", AutoscalerOwnedConfigMapName, err)
	}
	return cm
}

// -- set --

// TestSetAutoscalerOwnedWith_CreatesMarker covers the "set, not previously
// set" row of the spec's I/O matrix: the ConfigMap is created carrying an
// RFC3339 setAt, and the call reports that it is now owned.
func TestSetAutoscalerOwnedWith_CreatesMarker(t *testing.T) {
	client := fake.NewSimpleClientset()
	before := time.Now().UTC().Add(-time.Second)

	ownership, created, err := SetAutoscalerOwnedWith(context.Background(), client, "")
	if err != nil {
		t.Fatalf("SetAutoscalerOwnedWith() error = %v, want nil", err)
	}
	if !created {
		t.Fatal("created = false, want true for a marker that did not exist")
	}
	if !ownership.Owned {
		t.Fatal("Owned = false, want true right after set")
	}
	if !ownership.SetAtKnown() {
		t.Fatal("SetAtKnown() = false, want a recorded timestamp")
	}
	if ownership.SetAt.Before(before) || ownership.SetAt.After(time.Now().UTC().Add(time.Second)) {
		t.Fatalf("SetAt = %v, want roughly now", ownership.SetAt)
	}

	cm := getMarker(t, client)
	raw, ok := cm.Data[autoscalerOwnedSetAtKey]
	if !ok {
		t.Fatalf("marker data = %v, want a %q key", cm.Data, autoscalerOwnedSetAtKey)
	}
	if _, parseErr := time.Parse(time.RFC3339, raw); parseErr != nil {
		t.Fatalf("setAt = %q, want RFC3339: %v", raw, parseErr)
	}
	// An omitted note must not materialize as an empty key: the key's
	// absence is what "no note" looks like on the cluster.
	if _, hasNote := cm.Data[autoscalerOwnedNoteKey]; hasNote {
		t.Fatalf("marker data = %v, want no %q key when no note was given", cm.Data, autoscalerOwnedNoteKey)
	}
}

func TestSetAutoscalerOwnedWith_RecordsTheOperatorNote(t *testing.T) {
	client := fake.NewSimpleClientset()

	ownership, _, err := SetAutoscalerOwnedWith(context.Background(), client, "drake run 17")
	if err != nil {
		t.Fatalf("SetAutoscalerOwnedWith() error = %v, want nil", err)
	}
	if ownership.Note != "drake run 17" {
		t.Fatalf("Note = %q, want %q", ownership.Note, "drake run 17")
	}
	if got := getMarker(t, client).Data[autoscalerOwnedNoteKey]; got != "drake run 17" {
		t.Fatalf("marker note = %q, want %q", got, "drake run 17")
	}
}

// TestSetAutoscalerOwnedWith_IsIdempotentAndPreservesSetAt covers the "set,
// already set" row: the second call succeeds, reports it did not create
// anything, and leaves the original setAt (and note) exactly as they were
// -- an operator scripting a run must not have to branch on the current
// state, and the timestamp that matters is when ownership began.
func TestSetAutoscalerOwnedWith_IsIdempotentAndPreservesSetAt(t *testing.T) {
	original := time.Date(2026, 10, 20, 8, 0, 0, 0, time.UTC)
	client := fake.NewSimpleClientset(autoscalerOwnedMarker(map[string]string{
		autoscalerOwnedSetAtKey: original.Format(time.RFC3339),
		autoscalerOwnedNoteKey:  "first run",
	}))

	ownership, created, err := SetAutoscalerOwnedWith(context.Background(), client, "second run")
	if err != nil {
		t.Fatalf("SetAutoscalerOwnedWith() error = %v, want nil (setting while set is idempotent)", err)
	}
	if created {
		t.Fatal("created = true, want false when the marker already existed")
	}
	if !ownership.Owned {
		t.Fatal("Owned = false, want true")
	}
	if !ownership.SetAt.Equal(original) {
		t.Fatalf("SetAt = %v, want the original %v preserved", ownership.SetAt, original)
	}
	if ownership.Note != "first run" {
		t.Fatalf("Note = %q, want the original %q preserved", ownership.Note, "first run")
	}

	cm := getMarker(t, client)
	if cm.Data[autoscalerOwnedSetAtKey] != original.Format(time.RFC3339) {
		t.Fatalf("stored setAt = %q, want the original %q untouched", cm.Data[autoscalerOwnedSetAtKey], original.Format(time.RFC3339))
	}
	if cm.Data[autoscalerOwnedNoteKey] != "first run" {
		t.Fatalf("stored note = %q, want the original %q untouched", cm.Data[autoscalerOwnedNoteKey], "first run")
	}
}

// TestSetAutoscalerOwnedWith_IdempotentOverAMalformedMarker confirms the
// already-set path does not depend on the existing marker being parseable:
// it still reports owned, with an unknown timestamp, rather than erroring
// or overwriting.
func TestSetAutoscalerOwnedWith_IdempotentOverAMalformedMarker(t *testing.T) {
	client := fake.NewSimpleClientset(autoscalerOwnedMarker(map[string]string{autoscalerOwnedSetAtKey: "not-a-timestamp"}))

	ownership, created, err := SetAutoscalerOwnedWith(context.Background(), client, "")
	if err != nil {
		t.Fatalf("SetAutoscalerOwnedWith() error = %v, want nil", err)
	}
	if created {
		t.Fatal("created = true, want false")
	}
	if !ownership.Owned || ownership.SetAtKnown() {
		t.Fatalf("ownership = %+v, want Owned with an unknown setAt", ownership)
	}
	if got := getMarker(t, client).Data[autoscalerOwnedSetAtKey]; got != "not-a-timestamp" {
		t.Fatalf("stored setAt = %q, want the existing marker left untouched", got)
	}
}

func TestSetAutoscalerOwnedWith_CreateFailureSurfaces(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("create", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})

	if _, _, err := SetAutoscalerOwnedWith(context.Background(), client, ""); err == nil {
		t.Fatal("SetAutoscalerOwnedWith() error = nil, want the create failure to propagate")
	}
}

// -- clear --

// TestClearAutoscalerOwnedWith_DeletesMarker covers the "clear, set" row:
// the ConfigMap is deleted and the call reports that it had been set.
func TestClearAutoscalerOwnedWith_DeletesMarker(t *testing.T) {
	client := fake.NewSimpleClientset(autoscalerOwnedMarker(map[string]string{
		autoscalerOwnedSetAtKey: time.Now().UTC().Format(time.RFC3339),
	}))

	wasSet, err := ClearAutoscalerOwnedWith(context.Background(), client)
	if err != nil {
		t.Fatalf("ClearAutoscalerOwnedWith() error = %v, want nil", err)
	}
	if !wasSet {
		t.Fatal("wasSet = false, want true when the marker existed")
	}

	if _, getErr := client.CoreV1().ConfigMaps(Namespace).Get(context.Background(), AutoscalerOwnedConfigMapName, metav1.GetOptions{}); !apierrors.IsNotFound(getErr) {
		t.Fatalf("marker get error = %v, want NotFound after clear", getErr)
	}
	ownership, readErr := ReadAutoscalerOwnershipWith(context.Background(), client)
	if readErr != nil {
		t.Fatalf("ReadAutoscalerOwnershipWith() error = %v, want nil", readErr)
	}
	if ownership.Owned {
		t.Fatal("Owned = true after clear, want false")
	}
}

// TestClearAutoscalerOwnedWith_IsIdempotentWhenAlreadyClear covers the
// "clear, not set" row: the Delete's NotFound is the success case, and the
// call reports that there was nothing to clear.
func TestClearAutoscalerOwnedWith_IsIdempotentWhenAlreadyClear(t *testing.T) {
	client := fake.NewSimpleClientset()

	wasSet, err := ClearAutoscalerOwnedWith(context.Background(), client)
	if err != nil {
		t.Fatalf("ClearAutoscalerOwnedWith() error = %v, want nil (clearing while clear is idempotent)", err)
	}
	if wasSet {
		t.Fatal("wasSet = true, want false when no marker existed")
	}
}

// TestSetThenClearTwiceIsIdempotentBothWays runs the full operator
// sequence both verbs are meant to tolerate being repeated.
func TestSetThenClearTwiceIsIdempotentBothWays(t *testing.T) {
	client := fake.NewSimpleClientset()
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		if _, _, err := SetAutoscalerOwnedWith(ctx, client, ""); err != nil {
			t.Fatalf("set #%d error = %v, want nil", i+1, err)
		}
		ownership, err := ReadAutoscalerOwnershipWith(ctx, client)
		if err != nil || !ownership.Owned {
			t.Fatalf("after set #%d: ownership = %+v, err = %v, want owned", i+1, ownership, err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := ClearAutoscalerOwnedWith(ctx, client); err != nil {
			t.Fatalf("clear #%d error = %v, want nil", i+1, err)
		}
		ownership, err := ReadAutoscalerOwnershipWith(ctx, client)
		if err != nil || ownership.Owned {
			t.Fatalf("after clear #%d: ownership = %+v, err = %v, want not owned", i+1, ownership, err)
		}
	}
}

func TestClearAutoscalerOwnedWith_DeleteFailureSurfaces(t *testing.T) {
	client := fake.NewSimpleClientset(autoscalerOwnedMarker(nil))
	client.PrependReactor("delete", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})

	if _, err := ClearAutoscalerOwnedWith(context.Background(), client); err == nil {
		t.Fatal("ClearAutoscalerOwnedWith() error = nil, want the delete failure to propagate")
	}
}

// -- read --

func TestReadAutoscalerOwnershipWith_NotSet(t *testing.T) {
	ownership, err := ReadAutoscalerOwnershipWith(context.Background(), fake.NewSimpleClientset())
	if err != nil {
		t.Fatalf("ReadAutoscalerOwnershipWith() error = %v, want nil (an absent marker is not an error)", err)
	}
	if ownership.Owned {
		t.Fatal("Owned = true with no marker present, want false")
	}
	if ownership.SetAtKnown() {
		t.Fatalf("SetAtKnown() = true with no marker, want false (SetAt = %v)", ownership.SetAt)
	}
}

// TestReadAutoscalerOwnershipWith_MalformedMarkerStillReadsAsOwned covers
// the "marker present but malformed" row of the spec's I/O matrix, in both
// of its shapes: presence is the signal, so a marker with no setAt at all
// and one whose setAt cannot be parsed both read as owned with an unknown
// timestamp. Reading either as "not owned" would turn a corrupt marker
// into permission to scale.
func TestReadAutoscalerOwnershipWith_MalformedMarkerStillReadsAsOwned(t *testing.T) {
	cases := map[string]map[string]string{
		"no data at all":     nil,
		"setAt missing":      {autoscalerOwnedNoteKey: "a note but no timestamp"},
		"setAt unparseable":  {autoscalerOwnedSetAtKey: "yesterday-ish"},
		"setAt empty string": {autoscalerOwnedSetAtKey: ""},
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			client := fake.NewSimpleClientset(autoscalerOwnedMarker(data))

			ownership, err := ReadAutoscalerOwnershipWith(context.Background(), client)
			if err != nil {
				t.Fatalf("ReadAutoscalerOwnershipWith() error = %v, want nil", err)
			}
			if !ownership.Owned {
				t.Fatal("Owned = false for a malformed marker, want true (presence is the signal)")
			}
			if ownership.SetAtKnown() {
				t.Fatalf("SetAtKnown() = true, want false for a malformed marker (SetAt = %v)", ownership.SetAt)
			}
		})
	}
}

// TestReadAutoscalerOwnershipWith_ReadFailureIsAnError confirms a genuine
// read failure is never flattened into "clear": that would make a
// momentarily unreachable API server look like permission to scale.
func TestReadAutoscalerOwnershipWith_ReadFailureIsAnError(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})

	if _, err := ReadAutoscalerOwnershipWith(context.Background(), client); err == nil {
		t.Fatal("ReadAutoscalerOwnershipWith() error = nil, want the read failure surfaced rather than a false clear")
	}
}

// TestAutoscalerOwnership_IsClusterStateNotProcessState covers the AC that
// the flag survives a control-plane restart or a second client: the marker
// object alone carries the state, so a brand-new clientset seeded with
// nothing but that object reads exactly the same ownership. Nothing in
// this package caches it.
func TestAutoscalerOwnership_IsClusterStateNotProcessState(t *testing.T) {
	first := fake.NewSimpleClientset()
	set, _, err := SetAutoscalerOwnedWith(context.Background(), first, "run-a")
	if err != nil {
		t.Fatalf("SetAutoscalerOwnedWith() error = %v, want nil", err)
	}

	// A different client, a different in-process world -- the only thing
	// carried over is the cluster object itself.
	second := fake.NewSimpleClientset(getMarker(t, first))

	ownership, err := ReadAutoscalerOwnershipWith(context.Background(), second)
	if err != nil {
		t.Fatalf("ReadAutoscalerOwnershipWith() error = %v, want nil", err)
	}
	if !ownership.Owned {
		t.Fatal("Owned = false from a second client, want true (the marker is cluster state)")
	}
	// Equality, not a truncation dance: SetAutoscalerOwnedWith reports the
	// same second-precision timestamp it stores.
	if !ownership.SetAt.Equal(set.SetAt) {
		t.Fatalf("SetAt = %v, want the stored %v", ownership.SetAt, set.SetAt)
	}
	if ownership.Note != "run-a" {
		t.Fatalf("Note = %q, want %q", ownership.Note, "run-a")
	}
}

// -- the 409 envelope --

// TestNewAutoscalerOwnedError covers the refusal's exact code and status
// and that its message names the flag's marker and when it was set, so an
// operator reading nothing but the error knows what to clear.
func TestNewAutoscalerOwnedError(t *testing.T) {
	setAt := time.Date(2026, 10, 27, 11, 30, 0, 0, time.UTC)
	err := NewAutoscalerOwnedError("scale", AutoscalerOwnership{Owned: true, SetAt: setAt})

	if err.HTTPStatus != 409 {
		t.Fatalf("HTTPStatus = %d, want 409", err.HTTPStatus)
	}
	if err.Code != "autoscaler_owned" {
		t.Fatalf("Code = %q, want %q", err.Code, "autoscaler_owned")
	}
	for _, want := range []string{"scale:", AutoscalerOwnedConfigMapName, Namespace, setAt.Format(time.RFC3339)} {
		if !strings.Contains(err.Message, want) {
			t.Errorf("Message = %q, want it to name %q", err.Message, want)
		}
	}
}

// TestNewAutoscalerOwnedError_NamesTheRefusedOperation pins the one thing
// the operation parameter exists for: CAP-4's episode reset refuses under
// the same code, and an operator reading the message has to be told which
// operation was refused rather than always being told "scale".
func TestNewAutoscalerOwnedError_NamesTheRefusedOperation(t *testing.T) {
	err := NewAutoscalerOwnedError("reset", AutoscalerOwnership{Owned: true, SetAt: time.Now().UTC()})

	if !strings.HasPrefix(err.Message, "reset: ") {
		t.Fatalf("Message = %q, want it to open with the refused operation", err.Message)
	}
	if strings.Contains(err.Message, "scale:") {
		t.Fatalf("Message = %q, want no hardcoded scale prefix", err.Message)
	}
}

// TestNewAutoscalerOwnedError_UnknownSetAt confirms a malformed marker's
// refusal still carries the same code and status, naming the timestamp as
// unknown rather than printing a zero time.
func TestNewAutoscalerOwnedError_UnknownSetAt(t *testing.T) {
	err := NewAutoscalerOwnedError("reset", AutoscalerOwnership{Owned: true})

	if err.HTTPStatus != 409 || err.Code != "autoscaler_owned" {
		t.Fatalf("HTTPStatus/Code = %d/%q, want 409/%q", err.HTTPStatus, err.Code, "autoscaler_owned")
	}
	if !strings.Contains(err.Message, "unknown time") {
		t.Fatalf("Message = %q, want it to name the timestamp as unknown", err.Message)
	}
	if strings.Contains(err.Message, "0001-01-01") {
		t.Fatalf("Message = %q, want no zero time printed", err.Message)
	}
}

// TestSetAutoscalerOwnedWith_MarkerVanishingMidCallIsAnError pins the one
// direction this family must never fail in. The Create reports
// AlreadyExists, but by the time the re-read runs the marker is gone (a
// concurrent clear, or a teardown) -- so the honest answer is an error.
// Returning the not-owned read would have the caller print "already set"
// while nothing in fact refuses a scale.
func TestSetAutoscalerOwnedWith_MarkerVanishingMidCallIsAnError(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("create", "configmaps", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewAlreadyExists(corev1.Resource("configmaps"), AutoscalerOwnedConfigMapName)
	})

	ownership, created, err := SetAutoscalerOwnedWith(context.Background(), client, "")
	if err == nil {
		t.Fatal("SetAutoscalerOwnedWith() error = nil, want an error: ownership was never established")
	}
	if created {
		t.Error("created = true, want false")
	}
	if ownership.Owned {
		t.Error("Owned = true, want false -- the marker is gone")
	}
	if !strings.Contains(err.Error(), "re-run set") {
		t.Errorf("error = %q, want it to tell the operator to re-run set", err.Error())
	}
}
