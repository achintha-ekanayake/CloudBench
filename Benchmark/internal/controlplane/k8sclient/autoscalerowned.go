package k8sclient

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// AutoscalerOwnedConfigMapName is the literal name of the ConfigMap that
// carries CAP-5's autoscaler-owned flag: its *presence* in Namespace means
// an autoscaler under test owns `replicas`, and its absence means nothing
// does. It is deliberately a ConfigMap and deliberately not the lifecycle
// Lease (lock.go): that Lease is transient by design -- created per
// operation, taken over once leaseDurationFor's staleness window passes,
// and released on completion -- so a durable flag stored there would
// expire on its own. `cloudbench-metadata` (metadata.go) is the precedent
// for a ConfigMap holding cluster-side state this package reads; unlike
// that one, this marker is created and deleted by the CLI rather than
// installed by the chart.
//
// Exported so an operator-facing caller (and the 409 message below) can
// name the exact object to inspect or delete with `kubectl`.
const AutoscalerOwnedConfigMapName = "cloudbench-autoscaler-owned"

// The marker's two data keys. setAt is an RFC3339 UTC timestamp recorded
// when the flag was first set (ARCHITECTURE-SPINE.md's Consistency
// Conventions); note is an optional free-text line from the operator who
// set it. Both are for the operator's benefit only -- neither is consulted
// by the guard, which reads presence alone (see ReadAutoscalerOwnershipWith).
const (
	autoscalerOwnedSetAtKey = "setAt"
	autoscalerOwnedNoteKey  = "note"
)

// AutoscalerOwnership is the marker's observed state: whether the flag is
// set and, if so, the timestamp and note it carries.
//
// SetAt is the zero time whenever the marker exists but its setAt is
// missing or unparseable. That combination -- Owned true, SetAt zero -- is
// the deliberate fail-safe: presence is the signal, so a corrupt marker
// still denies scaling and merely reports an unknown timestamp. Reading a
// marker nobody can parse as "not owned" would turn corruption into
// permission to scale, which is the one failure this flag exists to
// prevent.
type AutoscalerOwnership struct {
	Owned bool
	SetAt time.Time
	Note  string
}

// SetAtKnown reports whether SetAt carries a real timestamp, i.e. whether
// the marker's own setAt value parsed. Callers rendering the timestamp for
// an operator use this rather than comparing against time.Time{}
// themselves.
func (o AutoscalerOwnership) SetAtKnown() bool {
	return !o.SetAt.IsZero()
}

// SetAutoscalerOwned sets the autoscaler-owned flag against a real
// cluster: it loads the kubeconfig and delegates to
// SetAutoscalerOwnedWith. note may be empty.
func SetAutoscalerOwned(ctx context.Context, kubeconfigPath, note string) (AutoscalerOwnership, bool, error) {
	client, err := clientForKubeconfig(kubeconfigPath)
	if err != nil {
		return AutoscalerOwnership{}, false, err
	}
	return SetAutoscalerOwnedWith(ctx, client, note)
}

// SetAutoscalerOwnedWith creates the marker ConfigMap, reporting the
// resulting ownership and whether this call is what created it. It is
// idempotent: setting while already set succeeds and leaves the existing
// marker completely untouched -- the original setAt (and note) are
// preserved, because the value an operator cares about is when ownership
// *began*, not when it was last re-asserted. An operator scripting a run
// therefore never has to branch on the current state.
//
// Split from SetAutoscalerOwned as a testable seam (mirrors ScaleWith/
// StatusWith/LoadMetadata): it takes the Kubernetes client as an
// interface, so it can be exercised against a fake clientset alone.
func SetAutoscalerOwnedWith(ctx context.Context, client kubernetes.Interface, note string) (AutoscalerOwnership, bool, error) {
	// Truncated to the second because that is all RFC3339 (the format the
	// marker stores, per ARCHITECTURE-SPINE.md's Consistency Conventions)
	// preserves. Without this the timestamp this call reports carries
	// nanoseconds the cluster never stored, so it would never equal what
	// any later read -- or `lifecycle status` -- reports for the same flag.
	setAt := time.Now().UTC().Truncate(time.Second)
	data := map[string]string{autoscalerOwnedSetAtKey: setAt.Format(time.RFC3339)}
	if note != "" {
		data[autoscalerOwnedNoteKey] = note
	}

	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      AutoscalerOwnedConfigMapName,
			Namespace: Namespace,
		},
		Data: data,
	}

	_, err := client.CoreV1().ConfigMaps(Namespace).Create(ctx, cm, metav1.CreateOptions{})
	if err == nil {
		return AutoscalerOwnership{Owned: true, SetAt: setAt, Note: note}, true, nil
	}
	if !apierrors.IsAlreadyExists(err) {
		return AutoscalerOwnership{}, false, fmt.Errorf("autoscaler-owned set: create configmap %q in namespace %q (is the benchmark installed? try `lifecycle install`): %w", AutoscalerOwnedConfigMapName, Namespace, err)
	}

	// Already set. Report the marker as it stands rather than the
	// timestamp this call would have written -- including when it is
	// malformed, in which case the read below still reports it owned with
	// an unknown setAt.
	existing, readErr := ReadAutoscalerOwnershipWith(ctx, client)
	if readErr != nil {
		return AutoscalerOwnership{}, false, readErr
	}
	// The marker was deleted between our Create and this Get -- a
	// concurrent `clear`, or a teardown. Reporting the ownership we just
	// read would be reporting "not owned" out of a function whose whole
	// job is to establish ownership, and the caller would print "already
	// set" while nothing in fact denies a scale. This is the one direction
	// this family must never fail in, so it is an error: the operator
	// re-runs `set` against a known state instead of trusting a race.
	if !existing.Owned {
		return AutoscalerOwnership{}, false, fmt.Errorf(
			"autoscaler-owned set: configmap %q in namespace %q already existed but was gone when re-read (concurrent clear or teardown); ownership was NOT established -- re-run set",
			AutoscalerOwnedConfigMapName, Namespace,
		)
	}
	return existing, false, nil
}

// ClearAutoscalerOwned clears the autoscaler-owned flag against a real
// cluster: it loads the kubeconfig and delegates to
// ClearAutoscalerOwnedWith.
func ClearAutoscalerOwned(ctx context.Context, kubeconfigPath string) (bool, error) {
	client, err := clientForKubeconfig(kubeconfigPath)
	if err != nil {
		return false, err
	}
	return ClearAutoscalerOwnedWith(ctx, client)
}

// ClearAutoscalerOwnedWith deletes the marker ConfigMap, reporting whether
// the flag had in fact been set. It is idempotent: clearing while already
// clear succeeds (the Delete's NotFound is the success case, not an
// error), returning false so a caller can say so rather than claiming it
// changed something.
func ClearAutoscalerOwnedWith(ctx context.Context, client kubernetes.Interface) (bool, error) {
	err := client.CoreV1().ConfigMaps(Namespace).Delete(ctx, AutoscalerOwnedConfigMapName, metav1.DeleteOptions{})
	if err == nil {
		return true, nil
	}
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	return false, fmt.Errorf("autoscaler-owned clear: delete configmap %q in namespace %q: %w", AutoscalerOwnedConfigMapName, Namespace, err)
}

// ReadAutoscalerOwnership reads the flag's state against a real cluster:
// it loads the kubeconfig and delegates to ReadAutoscalerOwnershipWith.
func ReadAutoscalerOwnership(ctx context.Context, kubeconfigPath string) (AutoscalerOwnership, error) {
	client, err := clientForKubeconfig(kubeconfigPath)
	if err != nil {
		return AutoscalerOwnership{}, err
	}
	return ReadAutoscalerOwnershipWith(ctx, client)
}

// ReadAutoscalerOwnershipWith reads the marker from the cluster on every
// call -- never from a process-level cache. That is what makes the flag
// survive a control-plane restart and makes a second client see the same
// state, which CAP-5 requires.
//
// A read failure is returned as an error and never flattened into "not
// owned": the guard must refuse to decide rather than decide wrongly in
// the permissive direction. The one NotFound case is not a failure -- it
// is the flag being clear.
func ReadAutoscalerOwnershipWith(ctx context.Context, client kubernetes.Interface) (AutoscalerOwnership, error) {
	cm, err := client.CoreV1().ConfigMaps(Namespace).Get(ctx, AutoscalerOwnedConfigMapName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return AutoscalerOwnership{}, nil
		}
		return AutoscalerOwnership{}, fmt.Errorf("autoscaler-owned: get configmap %q in namespace %q: %w", AutoscalerOwnedConfigMapName, Namespace, err)
	}

	// Presence is the signal: everything below is best-effort decoration
	// on an already-settled "owned". A missing or unparseable setAt leaves
	// SetAt zero (SetAtKnown false) and never downgrades Owned.
	ownership := AutoscalerOwnership{Owned: true, Note: cm.Data[autoscalerOwnedNoteKey]}
	if raw, ok := cm.Data[autoscalerOwnedSetAtKey]; ok {
		if setAt, parseErr := time.Parse(time.RFC3339, raw); parseErr == nil {
			ownership.SetAt = setAt.UTC()
		}
	}
	return ownership, nil
}

// clientForKubeconfig is the LoadConfig+NewClient pair every cluster-
// facing entry point in this file opens with, factored out so the three
// of them don't repeat it.
func clientForKubeconfig(kubeconfigPath string) (kubernetes.Interface, error) {
	cfg, err := LoadConfig(kubeconfigPath)
	if err != nil {
		return nil, err
	}
	return NewClient(cfg)
}
