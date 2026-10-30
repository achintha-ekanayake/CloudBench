package k8sclient

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// EpisodeConfigMapName is the literal name of the ConfigMap that carries
// CAP-4's episode id: the identity of the last baseline an episode reset
// actually reached. Its presence plus its value are the whole signal, and
// it is stored exactly the way CAP-5's autoscaler-owned marker is
// (autoscalerowned.go) and for the same reason -- a ConfigMap survives a
// control-plane restart and a second client reads the same answer, which
// the lifecycle Lease (lock.go) deliberately does not, being created per
// operation and taken over once its staleness window passes.
//
// Unlike the autoscaler-owned marker, this one is never deleted: a reset
// replaces it, because a fresh id per reset is the point. Like it, the
// object is created by the CLI rather than installed by the chart, and the
// name is exported so an operator can inspect it with `kubectl`.
const EpisodeConfigMapName = "cloudbench-episode"

// The marker's two data keys. id is the opaque episode identifier; setAt
// is an RFC3339 UTC timestamp recorded when the reset that produced it
// completed (ARCHITECTURE-SPINE.md's Consistency Conventions). Nothing
// parses id -- see NewEpisodeID.
const (
	episodeIDKey    = "id"
	episodeSetAtKey = "setAt"
)

// Episode is the marker's observed state: whether an episode has ever been
// recorded and, if so, its id and the timestamp it carries.
//
// SetAt is the zero time whenever the marker exists but its setAt is
// missing or unparseable, exactly as AutoscalerOwnership handles the same
// corruption: presence plus the id is the signal, so an unreadable
// timestamp is reported as unknown rather than downgrading the episode to
// "never reset". An operator who can see an id has reached a baseline
// whatever the clock says.
type Episode struct {
	Present bool
	ID      string
	SetAt   time.Time
}

// SetAtKnown reports whether SetAt carries a real timestamp, i.e. whether
// the marker's own setAt value parsed. Callers rendering the timestamp for
// an operator use this rather than comparing against time.Time{}
// themselves.
func (e Episode) SetAtKnown() bool {
	return !e.SetAt.IsZero()
}

// NewEpisodeID returns a fresh, opaque episode id: a UTC stamp in the same
// `20060102T150405Z` form cmd/scaleout-recorder already uses for its run
// ids, plus eight hex characters from crypto/rand.
//
// Opaque means nothing parses it. The stamp is there only so a human
// comparing two markers can see which is newer, and the random suffix so
// two resets inside the same second still produce different ids -- which
// matters because the id is the one thing a second reset is supposed to
// change. Stdlib only: an id generator is not worth a module.
func NewEpisodeID() (string, error) {
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return "", fmt.Errorf("episode: generate id: %w", err)
	}
	return fmt.Sprintf("%s-%s", time.Now().UTC().Format("20060102T150405Z"), hex.EncodeToString(suffix)), nil
}

// WriteEpisodeWith creates the marker ConfigMap with a fresh id, replacing
// whatever it held before, and reports what it wrote.
//
// There is deliberately no kubeconfig-loading WriteEpisode wrapper beside
// it, unlike Scale/Status/SetAutoscalerOwned: both callers of this family
// -- internal/episode's reset and StatusWith -- already hold a client, so
// a wrapper would have no caller and would add a seventh copy of the
// LoadConfig+NewClient pair this package already duplicates five times
// over (logged in deferred-work.md against Story 8.8).
//
// Replacing rather than refusing is deliberate and is the opposite of
// SetAutoscalerOwnedWith's idempotence: that marker records when a run's
// ownership *began*, so a second `set` must not move it, while this one
// records which baseline is current, so a second reset must. Two
// consecutive resets therefore leave the same observable state except for
// this id, which is what CAP-4 asks for -- an operator can tell the two
// runs apart.
//
// Split from WriteEpisode as a testable seam (mirrors ScaleWith/StatusWith/
// SetAutoscalerOwnedWith): it takes the Kubernetes client as an interface,
// so it can be exercised against a fake clientset alone.
func WriteEpisodeWith(ctx context.Context, client kubernetes.Interface) (Episode, error) {
	id, err := NewEpisodeID()
	if err != nil {
		return Episode{}, err
	}

	// Truncated to the second because that is all RFC3339 preserves, so
	// the timestamp this call reports is the one a later read -- or
	// `lifecycle status` -- reports for the same marker. Without this the
	// value would carry nanoseconds the cluster never stored.
	setAt := time.Now().UTC().Truncate(time.Second)
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      EpisodeConfigMapName,
			Namespace: Namespace,
		},
		Data: map[string]string{
			episodeIDKey:    id,
			episodeSetAtKey: setAt.Format(time.RFC3339),
		},
	}

	_, err = client.CoreV1().ConfigMaps(Namespace).Create(ctx, cm, metav1.CreateOptions{})
	if err == nil {
		return Episode{Present: true, ID: id, SetAt: setAt}, nil
	}
	if !apierrors.IsAlreadyExists(err) {
		return Episode{}, fmt.Errorf("episode: create configmap %q in namespace %q (is the benchmark installed? try `lifecycle install`): %w", EpisodeConfigMapName, Namespace, err)
	}

	// An Update rather than a delete-then-create: the marker's whole
	// purpose is to be readable at all times, and a window in which no
	// episode is recorded would make a concurrent reader believe the
	// application has never been reset.
	if _, err := client.CoreV1().ConfigMaps(Namespace).Update(ctx, cm, metav1.UpdateOptions{}); err != nil {
		return Episode{}, fmt.Errorf("episode: replace configmap %q in namespace %q: %w", EpisodeConfigMapName, Namespace, err)
	}
	return Episode{Present: true, ID: id, SetAt: setAt}, nil
}

// ReadEpisodeWith reads the marker from the cluster on every call, never
// from a process-level cache -- which is what makes the id survive a
// control-plane restart and makes a second client see the same episode.
//
// A read failure is returned as an error and never flattened into "no
// episode": reporting a baseline as unknown when the marker simply could
// not be read would make a run look uncomparable when it is not, and the
// opposite -- reporting the last known id after a failed read -- would be
// worse. The one NotFound case is not a failure: it is the application
// never having been reset.
func ReadEpisodeWith(ctx context.Context, client kubernetes.Interface) (Episode, error) {
	cm, err := client.CoreV1().ConfigMaps(Namespace).Get(ctx, EpisodeConfigMapName, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return Episode{}, nil
		}
		return Episode{}, fmt.Errorf("episode: get configmap %q in namespace %q: %w", EpisodeConfigMapName, Namespace, err)
	}

	// A marker with no id is corrupt, not an episode: the id IS the
	// signal here (unlike the autoscaler-owned flag, where presence
	// alone is), so there is nothing to report and nothing to fail
	// closed on -- an empty id would otherwise be rendered as an episode
	// whose name is blank.
	id := cm.Data[episodeIDKey]
	if id == "" {
		return Episode{}, fmt.Errorf("episode: configmap %q in namespace %q carries no %q value: the marker is corrupt -- run `lifecycle reset` to record a baseline again", EpisodeConfigMapName, Namespace, episodeIDKey)
	}

	episode := Episode{Present: true, ID: id}
	if raw, ok := cm.Data[episodeSetAtKey]; ok {
		if setAt, parseErr := time.Parse(time.RFC3339, raw); parseErr == nil {
			episode.SetAt = setAt.UTC()
		}
	}
	return episode, nil
}
