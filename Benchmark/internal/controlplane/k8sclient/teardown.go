package k8sclient

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/kube"
)

// uninstaller abstracts the Helm operations TeardownWith needs. It mirrors
// deploy.go's releaser (the exists() check is identical), extended with
// uninstall() in place of releaser's install()/upgrade() pair -- splitting
// it out lets TeardownWith's release-not-found and lock-handling decision
// logic be unit-tested against a fake/mock, per the spec's Design Notes,
// without invoking Helm's SDK or a network call. helmRelease (deploy.go)
// satisfies both interfaces.
type uninstaller interface {
	// exists reports whether the release is currently deployed.
	exists(ctx context.Context) (bool, error)
	// uninstall removes the already-existing Helm release.
	uninstall(ctx context.Context) error
}

// Teardown runs Lifecycle's teardown() step end-to-end against a real
// cluster: it loads the kubeconfig, builds a Helm action.Configuration, and
// delegates the release-not-found check, locking, Helm uninstall, and
// namespace deletion to TeardownWith. Unlike Deploy, it never loads the
// chart -- uninstalling only needs the release name, not the chart's
// contents.
func Teardown(ctx context.Context, kubeconfigPath string) error {
	cfg, err := LoadConfig(kubeconfigPath)
	if err != nil {
		return err
	}
	client, err := NewClient(cfg)
	if err != nil {
		return err
	}

	actionCfg, err := newHelmConfiguration(kubeconfigPath)
	if err != nil {
		return fmt.Errorf("teardown: configure helm: %w", err)
	}
	rel := &helmRelease{cfg: actionCfg}

	holder := fmt.Sprintf("control-plane-teardown-%d-%d", os.Getpid(), time.Now().UnixNano())
	return TeardownWith(ctx, client, rel, holder)
}

// TeardownWith implements teardown()'s decision logic: return AD-13's 404
// if the cloudbench namespace itself doesn't exist (checked before the lock
// is even acquired, mirroring DeployWith's own prerequisites-before-lock
// ordering) -- per the spec's amended not-deployed-semantics decision, the
// namespace (not the Helm release) is the gate, since namespace-exists is a
// strictly broader condition that's always true whenever the release
// exists, and it makes a retried teardown() self-healing: it otherwise
// acquires the lifecycle lock (AD-13's 409 if already held), tolerates the
// release already being gone (skips uninstall() rather than erroring, so a
// retry after a prior namespace-delete failure can still finish the job),
// Helm-uninstalls the release when it's still there, always attempts to
// delete the cloudbench namespace (cascading away install()'s placeholder
// Secret/PVC, Helm's own release-tracking Secrets, and the lifecycle lock
// Lease in one step), and always releases the lock afterwards -- a no-op if
// the namespace deletion has already removed the Lease (releaseLockFunc,
// lock.go, already tolerates a missing Lease). Split out from Teardown as a
// testable seam (mirrors DeployWith): it takes the Helm-facing operations
// as an interface, so this function can be exercised with fakes/mocks
// alone.
func TeardownWith(ctx context.Context, client kubernetes.Interface, rel uninstaller, holderIdentity string) (err error) {
	nsExists, nsErr := namespaceExists(ctx, client)
	if nsErr != nil {
		return fmt.Errorf("teardown: check namespace %q: %w", Namespace, nsErr)
	}
	if !nsExists {
		return NewNotDeployedError("teardown", fmt.Sprintf("namespace %q not found", Namespace))
	}

	releaseLock, lockErr := AcquireLock(ctx, client, holderIdentity, OperationTeardown)
	if lockErr != nil {
		return lockErr
	}
	defer func() {
		// A fresh, short-timeout context: ctx may already be at or past its
		// own deadline here (e.g. teardown() hit its outer timeout), and
		// reusing it would make the release call fail immediately in
		// exactly that case (mirrors DeployWith's deferred release). A
		// release failure is logged either way, not silently dropped, even
		// when the primary operation already failed and err is left as
		// that earlier error.
		releaseCtx, cancel := context.WithTimeout(context.Background(), LockReleaseTimeout)
		defer cancel()
		if relErr := releaseLock(releaseCtx); relErr != nil {
			log.Printf("k8sclient: teardown: failed to release lifecycle lock: %v", relErr)
			if err == nil {
				err = relErr
			}
		}
	}()

	exists, existsErr := rel.exists(ctx)
	if existsErr != nil {
		return fmt.Errorf("teardown: check existing release: %w", existsErr)
	}
	if exists {
		if unErr := rel.uninstall(ctx); unErr != nil {
			return fmt.Errorf("teardown: uninstall release %q: %w", ReleaseName, unErr)
		}
	}

	if delErr := deleteNamespace(ctx, client); delErr != nil {
		return fmt.Errorf("teardown: delete namespace %q: %w", Namespace, delErr)
	}

	return nil
}

// namespaceExists reports whether the cloudbench namespace currently
// exists -- teardown()'s AD-13 404 gate per the spec's amended
// not-deployed-semantics decision.
func namespaceExists(ctx context.Context, client kubernetes.Interface) (bool, error) {
	_, err := client.CoreV1().Namespaces().Get(ctx, Namespace, metav1.GetOptions{})
	if err != nil {
		if apierrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// deleteNamespace deletes the cloudbench namespace, per the spec's
// cleanup-mechanism decision: namespace deletion cascades to remove
// everything inside it (install()'s placeholder Secret/PVC, Helm's own
// release-storage Secrets, the lifecycle lock Lease) in one call, rather
// than reversing install()'s steps individually. It is fire-and-forget,
// matching install()'s own pattern of not blocking on eventual consistency:
// Kubernetes namespace termination is inherently asynchronous and can take
// longer than a reasonable CLI timeout, so this reports success once the
// delete request is accepted, not once termination has fully finished. A
// namespace that is already gone (e.g. a repeat teardown() racing a slow
// terminating namespace) is treated as success, not an error.
func deleteNamespace(ctx context.Context, client kubernetes.Interface) error {
	err := client.CoreV1().Namespaces().Delete(ctx, Namespace, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	return nil
}

// newUninstallAction builds the action.Uninstall used by
// helmRelease.uninstall. Split out so its field settings can be asserted
// directly in a unit test without needing to run a full uninstall (mirrors
// deploy.go's newInstallAction/newUpgradeAction).
func newUninstallAction(cfg *action.Configuration) *action.Uninstall {
	un := action.NewUninstall(cfg)
	// Required: Uninstall.Run's first step calls
	// GetWaiterWithOptions(u.WaitStrategy, ...), and the zero-value
	// strategy ("") makes Helm's kube.Client return "wait strategy not
	// set" immediately, failing every real uninstall before it deletes
	// anything. Matches newInstallAction/newUpgradeAction's own setting.
	un.WaitStrategy = kube.StatusWatcherStrategy
	// Helm v4's Uninstall action has no context-aware Run variant (unlike
	// Install/Upgrade's RunWithContext), so this Timeout is the only budget
	// it honors -- kept in sync with helmWaitTimeout (deploy.go) for the
	// same reason install/upgrade use it.
	un.Timeout = helmWaitTimeout
	return un
}

// uninstall is helmRelease's (deploy.go) uninstaller implementation. The
// ctx.Err() check is a cheap fail-fast guard: Helm v4's Uninstall.Run has
// no context-aware variant (unlike Install/Upgrade's RunWithContext), so
// without this an already-cancelled/expired context would otherwise be
// silently ignored and Run would still be attempted.
func (h *helmRelease) uninstall(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	un := newUninstallAction(h.cfg)
	_, err := un.Run(ReleaseName)
	return err
}
