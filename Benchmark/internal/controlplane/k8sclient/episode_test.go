package k8sclient

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// episodeMarker builds the marker ConfigMap directly, so a test can set up
// a pre-existing or deliberately corrupt marker without going through the
// writer.
func episodeMarker(data map[string]string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: EpisodeConfigMapName, Namespace: Namespace},
		Data:       data,
	}
}

func TestNewEpisodeID_IsStampedAndUnique(t *testing.T) {
	first, err := NewEpisodeID()
	if err != nil {
		t.Fatalf("NewEpisodeID() = %v", err)
	}
	second, err := NewEpisodeID()
	if err != nil {
		t.Fatalf("NewEpisodeID() = %v", err)
	}
	// Two ids generated inside the same second must still differ: a fresh
	// id per reset is the one thing a second reset is supposed to change.
	if first == second {
		t.Fatalf("two ids are identical (%q): the random suffix is not doing its job", first)
	}
	// The stamp exists only so a human comparing two markers can see which
	// is newer; nothing parses the id, so this asserts shape, not meaning.
	stamp, _, found := strings.Cut(first, "-")
	if !found {
		t.Fatalf("id %q has no stamp-suffix shape", first)
	}
	if _, err := time.Parse("20060102T150405Z", stamp); err != nil {
		t.Fatalf("id %q does not open with a sortable UTC stamp: %v", first, err)
	}
}

func TestWriteEpisodeWith_CreatesTheMarker(t *testing.T) {
	client := fake.NewSimpleClientset()

	episode, err := WriteEpisodeWith(context.Background(), client)
	if err != nil {
		t.Fatalf("WriteEpisodeWith() = %v", err)
	}
	if !episode.Present || episode.ID == "" {
		t.Fatalf("episode = %+v, want it present with an id", episode)
	}
	if !episode.SetAtKnown() {
		t.Fatal("SetAtKnown() = false, want the timestamp this call wrote")
	}
	// Truncated to the second, so the value this call reports is the value
	// a later read -- or `lifecycle status` -- reports for the same marker.
	if episode.SetAt.Nanosecond() != 0 {
		t.Fatalf("SetAt = %v, want it truncated to the second", episode.SetAt)
	}

	cm, err := client.CoreV1().ConfigMaps(Namespace).Get(context.Background(), EpisodeConfigMapName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("marker configmap %q not found: %v", EpisodeConfigMapName, err)
	}
	if cm.Data[episodeIDKey] != episode.ID {
		t.Fatalf("stored id = %q, want the reported %q", cm.Data[episodeIDKey], episode.ID)
	}
	if cm.Data[episodeSetAtKey] != episode.SetAt.Format(time.RFC3339) {
		t.Fatalf("stored setAt = %q, want %q", cm.Data[episodeSetAtKey], episode.SetAt.Format(time.RFC3339))
	}
}

// Writing over an existing marker REPLACES it, which is the opposite of
// SetAutoscalerOwnedWith's idempotence and for the opposite reason: that
// marker records when ownership began, this one records which baseline is
// current, so a second reset must move it.
func TestWriteEpisodeWith_ReplacesAnExistingMarker(t *testing.T) {
	client := fake.NewSimpleClientset(episodeMarker(map[string]string{
		episodeIDKey:    "20261029T120000Z-deadbeef",
		episodeSetAtKey: "2026-10-29T12:00:00Z",
	}))

	episode, err := WriteEpisodeWith(context.Background(), client)
	if err != nil {
		t.Fatalf("WriteEpisodeWith() = %v", err)
	}
	if episode.ID == "20261029T120000Z-deadbeef" {
		t.Fatal("the existing id was preserved, want a fresh one")
	}

	list, err := client.CoreV1().ConfigMaps(Namespace).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("list configmaps = %v", err)
	}
	markers := 0
	for _, cm := range list.Items {
		if cm.Name == EpisodeConfigMapName {
			markers++
			if cm.Data[episodeIDKey] != episode.ID {
				t.Fatalf("stored id = %q, want the new %q", cm.Data[episodeIDKey], episode.ID)
			}
		}
	}
	if markers != 1 {
		t.Fatalf("%d episode markers exist, want exactly 1", markers)
	}
}

func TestWriteEpisodeWith_CreateFailureSurfaces(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("create", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})

	if _, err := WriteEpisodeWith(context.Background(), client); err == nil {
		t.Fatal("WriteEpisodeWith() = nil, want the create failure to propagate")
	}
}

func TestWriteEpisodeWith_UpdateFailureSurfaces(t *testing.T) {
	client := fake.NewSimpleClientset(episodeMarker(map[string]string{episodeIDKey: "old"}))
	client.PrependReactor("update", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("conflict")
	})

	if _, err := WriteEpisodeWith(context.Background(), client); err == nil {
		t.Fatal("WriteEpisodeWith() = nil, want the replace failure to propagate")
	}
}

func TestReadEpisodeWith_ReadsWhatWasWritten(t *testing.T) {
	client := fake.NewSimpleClientset()
	written, err := WriteEpisodeWith(context.Background(), client)
	if err != nil {
		t.Fatalf("WriteEpisodeWith() = %v", err)
	}

	read, err := ReadEpisodeWith(context.Background(), client)
	if err != nil {
		t.Fatalf("ReadEpisodeWith() = %v", err)
	}
	if read != written {
		t.Fatalf("read %+v, want the written %+v", read, written)
	}
}

// No marker is not a failure: it is the application never having been
// reset to a declared baseline.
func TestReadEpisodeWith_AbsentMarkerIsNoEpisode(t *testing.T) {
	episode, err := ReadEpisodeWith(context.Background(), fake.NewSimpleClientset())
	if err != nil {
		t.Fatalf("ReadEpisodeWith() = %v, want nil on an absent marker", err)
	}
	if episode.Present || episode.ID != "" {
		t.Fatalf("episode = %+v, want the zero value", episode)
	}
}

// A marker whose setAt is unreadable still identifies its episode: the id
// is the signal here, so the timestamp is reported as unknown rather than
// downgrading the episode to "never reset".
func TestReadEpisodeWith_UnparseableSetAtStillCarriesTheID(t *testing.T) {
	client := fake.NewSimpleClientset(episodeMarker(map[string]string{
		episodeIDKey:    "20261029T120000Z-deadbeef",
		episodeSetAtKey: "whenever",
	}))

	episode, err := ReadEpisodeWith(context.Background(), client)
	if err != nil {
		t.Fatalf("ReadEpisodeWith() = %v", err)
	}
	if !episode.Present || episode.ID != "20261029T120000Z-deadbeef" {
		t.Fatalf("episode = %+v, want it present with its id", episode)
	}
	if episode.SetAtKnown() {
		t.Fatalf("SetAtKnown() = true, want the unparseable timestamp reported as unknown")
	}
}

// A marker with no id at all is corrupt, not an episode: rendering it
// would print an episode whose name is blank.
func TestReadEpisodeWith_MarkerWithNoIDIsAnError(t *testing.T) {
	client := fake.NewSimpleClientset(episodeMarker(map[string]string{episodeSetAtKey: "2026-10-29T12:00:00Z"}))

	_, err := ReadEpisodeWith(context.Background(), client)
	if err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("ReadEpisodeWith() = %v, want an error naming the marker as corrupt", err)
	}
}

// A read failure is never flattened into "no episode": reporting a
// baseline as unknown because the marker could not be read would make a
// run look uncomparable when it is not.
func TestReadEpisodeWith_ReadFailureIsNotNoEpisode(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "configmaps", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("dial tcp 127.0.0.1:6443: connect: connection refused")
	})

	episode, err := ReadEpisodeWith(context.Background(), client)
	if err == nil {
		t.Fatal("ReadEpisodeWith() = nil, want the read failure as an error")
	}
	if episode.Present {
		t.Fatalf("episode = %+v, want the zero value alongside the error", episode)
	}
}
